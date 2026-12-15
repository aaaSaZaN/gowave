package users

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"gowave/internal/database"
	"gowave/internal/jobs"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// BulkJobKind identifies resumable all-user / status-scoped bulk jobs.
	BulkJobKind       = "users-bulk"
	bulkJobTarget     = "users-bulk"
	bulkJobTimeout    = 30 * time.Minute
	bulkLockTimeout   = 5 * time.Second
	bulkBatchAttempts = 3
)

var errInvalidBulkInput = errors.New("invalid bulk request")

type bulkJobPayload struct {
	Op     string                 `json:"op"`
	Days   int                    `json:"days,omitempty"`
	Fields map[string]interface{} `json:"fields,omitempty"`
	Status string                 `json:"status,omitempty"`
	Now    time.Time              `json:"now"`
}

type bulkJobProgress struct {
	AfterID   uint64 `json:"afterId"`
	Processed int64  `json:"processed"`
}

// Expiry updates bind up to four values per user. Keep the database batches
// small enough that per-batch transactions release PostgreSQL row locks quickly
// while staying well below each dialect's parameter limit.
func bulkUserBatchSize(db *gorm.DB) int {
	if db.Dialector.Name() == "postgres" {
		return 5000
	}
	return 500
}

func (s *Service) effectiveBatchSize(db *gorm.DB) int {
	if s.batchSize > 0 {
		return s.batchSize
	}
	return bulkUserBatchSize(db)
}

func runBatchTx(ctx context.Context, db *gorm.DB, fn func(*gorm.DB) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var err error
	for attempt := 1; attempt <= bulkBatchAttempts; attempt++ {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		err = db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			if lockErr := database.SetLocalLockTimeout(tx, bulkLockTimeout); lockErr != nil {
				return lockErr
			}
			return fn(tx)
		})
		if err == nil || !database.IsRetryableTransactionError(err) || attempt == bulkBatchAttempts {
			return err
		}
		timer := time.NewTimer(time.Duration(attempt) * 25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}

// RegisterBulkJobs registers the resumable background handler for all-user and
// status-scoped bulk endpoints (202 Accepted).
func (s *Service) RegisterBulkJobs(queue *jobs.Queue) {
	queue.RegisterLongRunning(BulkJobKind, bulkJobTimeout, false, s.ApplyBulkJob)
}

func (s *Service) EnqueueBulkAllResetTraffic() error {
	return s.enqueueBulkJob(bulkJobPayload{Op: "reset-traffic", Now: time.Now().UTC()})
}

func (s *Service) EnqueueBulkAllExtendExpirationDate(days int) error {
	if err := validDays(days); err != nil {
		return fmt.Errorf("%w: %v", errInvalidBulkInput, err)
	}
	return s.enqueueBulkJob(bulkJobPayload{Op: "extend-expiration-date", Days: days, Now: time.Now().UTC()})
}

func (s *Service) EnqueueBulkAllUpdate(raw map[string]interface{}) error {
	if _, _, _, _, _, err := prepareBulkFields(raw); err != nil {
		return err
	}
	return s.enqueueBulkJob(bulkJobPayload{Op: "update", Fields: raw, Now: time.Now().UTC()})
}

func (s *Service) EnqueueBulkDeleteByStatus(status string) error {
	if !validStatus(status) {
		return fmt.Errorf("%w: invalid user status", errInvalidBulkInput)
	}
	return s.enqueueBulkJob(bulkJobPayload{Op: "delete-by-status", Status: status, Now: time.Now().UTC()})
}

func (s *Service) enqueueBulkJob(payload bulkJobPayload) error {
	return jobs.Enqueue(s.db, BulkJobKind, payload.Op, bulkJobTarget, jobs.NextRevision(), payload)
}

// ApplyBulkJob runs a persisted bulk operation one committed batch at a time.
// Each batch advances afterId and renews the job lease in the same transaction
// so restarts resume strictly after the last committed user without re-applying
// non-idempotent edits such as expiration extensions.
func (s *Service) ApplyBulkJob(ctx context.Context, job *database.Job) error {
	var payload bulkJobPayload
	if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
		return jobs.Permanent(fmt.Errorf("decode bulk job payload: %w", err))
	}
	now := payload.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	var progress bulkJobProgress
	if strings.TrimSpace(job.Result) != "" {
		if err := json.Unmarshal([]byte(job.Result), &progress); err != nil {
			return jobs.Permanent(fmt.Errorf("decode bulk job progress: %w", err))
		}
	}

	var match func(*gorm.DB) *gorm.DB
	var columns []string
	var update userBatchUpdate

	switch payload.Op {
	case "reset-traffic":
		match = allUsers
		columns = resetColumns
		update = resetTrafficBatchAt(now)
	case "extend-expiration-date":
		if err := validDays(payload.Days); err != nil {
			return jobs.Permanent(err)
		}
		match = allUsers
		columns = resetColumns
		update = extendExpirationBatch(payload.Days)
	case "update":
		fields, squads, hasSquads, status, changesCredentials, err := prepareBulkFields(payload.Fields)
		if err != nil {
			return jobs.Permanent(err)
		}
		match = allUsers
		columns = bulkUpdateColumns(status, hasSquads, changesCredentials, needsStatusReconcile(fields))
		update = func(tx *gorm.DB, users []database.User, instant time.Time) error {
			return updateFieldsBatch(tx, users, instant, fields, status, squads, hasSquads, changesCredentials)
		}
	case "delete-by-status":
		if !validStatus(payload.Status) {
			return jobs.Permanent(fmt.Errorf("invalid user status"))
		}
		match = func(q *gorm.DB) *gorm.DB { return q.Where("status = ?", payload.Status) }
		columns = deleteColumns
		update = deleteUsersBatch
	default:
		return jobs.Permanent(fmt.Errorf("unsupported bulk job op %q", payload.Op))
	}

	return s.runMatchingBatches(ctx, match, columns, now, update, job, &progress)
}

func (s *Service) BulkResetTraffic(ids []uint64) error {
	now := time.Now().UTC()
	return s.updateSelectedBatches(ids, resetColumns, now, resetTrafficBatchAt(now))
}

func (s *Service) BulkAllResetTraffic() error {
	now := time.Now().UTC()
	return s.runMatchingBatches(context.Background(), allUsers, resetColumns, now, resetTrafficBatchAt(now), nil, nil)
}

var (
	resetColumns  = []string{"id", "status", "expire_at", "vless_uuid"}
	deleteColumns = []string{"id", "vless_uuid"}
)

// ResetTrafficByStrategy applies the calendar's UTC selection in the database,
// committing each batch independently and skipping users already reset at or
// after instant so interrupted runs can resume safely.
func (s *Service) ResetTrafficByStrategy(strategy string, instant time.Time) error {
	instant = instant.UTC()
	now := time.Now().UTC()
	return s.runMatchingBatches(s.db.Statement.Context, func(q *gorm.DB) *gorm.DB {
		q = q.Where("traffic_limit_strategy = ?", strategy).
			Where("(last_traffic_reset_at IS NULL OR last_traffic_reset_at < ?)", instant)
		if strategy != "MONTH_ROLLING" {
			return q
		}
		monthStart := time.Date(instant.Year(), instant.Month(), 1, 0, 0, 0, 0, time.UTC)
		lastDay := monthStart.AddDate(0, 1, -1).Day()
		day := "CAST(strftime('%d', created_at) AS INTEGER)"
		if q.Dialector.Name() == "postgres" {
			day = "EXTRACT(DAY FROM created_at AT TIME ZONE 'UTC')"
		}
		q = q.Where("created_at < ?", monthStart)
		if instant.Day() == lastDay {
			return q.Where(day+" >= ?", lastDay)
		}
		return q.Where(day+" = ?", instant.Day())
	}, resetColumns, now, resetTrafficBatchAt(instant), nil, nil)
}

type userBatchUpdate func(*gorm.DB, []database.User, time.Time) error

func (s *Service) updateSelectedBatches(ids []uint64, columns []string, now time.Time, update userBatchUpdate) error {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	batchSize := s.effectiveBatchSize(s.db)
	for batch := range slices.Chunk(slices.Compact(ids), batchSize) {
		if err := runBatchTx(s.db.Statement.Context, s.db, func(tx *gorm.DB) error {
			users, err := loadUserBatch(tx, byIDs(batch), columns)
			if err != nil || len(users) == 0 {
				return err
			}
			return update(tx, users, now)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) runMatchingBatches(ctx context.Context, match func(*gorm.DB) *gorm.DB, columns []string, now time.Time, update userBatchUpdate, job *database.Job, progress *bulkJobProgress) error {
	if ctx == nil {
		ctx = context.Background()
	}
	batchSize := s.effectiveBatchSize(s.db)
	var after uint64
	if progress != nil {
		after = progress.AfterID
	}
	for {
		var count int
		var lastID uint64
		var nextLease time.Time
		var nextProgress bulkJobProgress
		err := runBatchTx(ctx, s.db, func(tx *gorm.DB) error {
			users, err := loadUserBatch(tx, func(q *gorm.DB) *gorm.DB {
				return match(q).Where("id > ?", after).Limit(batchSize)
			}, columns)
			if err != nil {
				return err
			}
			count = len(users)
			if count == 0 {
				return nil
			}
			lastID = users[count-1].ID
			if err := update(tx, users, now); err != nil {
				return err
			}
			if job != nil && progress != nil {
				nextProgress = bulkJobProgress{
					AfterID:   lastID,
					Processed: progress.Processed + int64(count),
				}
				lease, ok, err := jobs.Checkpoint(tx, job, nextProgress, jobs.DefaultLeaseDuration)
				if err != nil {
					return err
				}
				if !ok {
					return jobs.ErrLeaseLost
				}
				nextLease = lease
			}
			return nil
		})
		if err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		after = lastID
		if job != nil && progress != nil {
			*progress = nextProgress
			leaseCopy := nextLease
			job.LeaseUntil = &leaseCopy
		}
		if count < batchSize {
			return nil
		}
	}
}

func loadUserBatch(tx *gorm.DB, match func(*gorm.DB) *gorm.DB, columns []string) ([]database.User, error) {
	var users []database.User
	query := match(tx.Model(&database.User{})).Select(columns).Order("id")
	if tx.Dialector.Name() == "postgres" {
		query = query.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	err := query.Find(&users).Error
	return users, err
}

func resetTrafficBatchAt(resetAt time.Time) userBatchUpdate {
	return func(tx *gorm.DB, users []database.User, _ time.Time) error {
		batchNow := time.Now().UTC()
		ids := make([]uint64, 0, len(users))
		var reactivated []uint64
		var nodeUpdates []jobs.UserSync
		for i := range users {
			u := &users[i]
			ids = append(ids, u.ID)
			if u.Status == "LIMITED" && u.ExpireAt.After(batchNow) {
				reactivated = append(reactivated, u.ID)
				nodeUpdates = append(nodeUpdates, jobs.UserSync{ID: u.ID, VlessUUID: u.VlessUUID})
			}
		}
		tx = database.WithUserChange(tx, ids)
		if err := tx.Model(&database.UserTraffic{}).Where("id IN ?", ids).Update("used_traffic_bytes", 0).Error; err != nil {
			return err
		}
		if err := tx.Model(&database.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
			"status": gorm.Expr("CASE WHEN id IN ? THEN 'ACTIVE' WHEN status = 'LIMITED' THEN 'EXPIRED' ELSE status END", reactivated),
			"last_traffic_reset_at": gorm.Expr(
				"CASE WHEN last_traffic_reset_at IS NULL OR last_traffic_reset_at < ? THEN ? ELSE last_traffic_reset_at END",
				resetAt, resetAt,
			),
			"last_triggered_threshold": 0,
			"revision":                 gorm.Expr("COALESCE(revision, 0) + 1"),
			"updated_at":               batchNow,
		}).Error; err != nil {
			return err
		}
		return jobs.EnqueueUserBatch(tx, nodeUpdates)
	}
}

func deleteUsersBatch(tx *gorm.DB, users []database.User, _ time.Time) error {
	ids := make([]uint64, 0, len(users))
	nodeUpdates := make([]jobs.UserSync, 0, len(users))
	for i := range users {
		u := &users[i]
		ids = append(ids, u.ID)
		nodeUpdates = append(nodeUpdates, jobs.UserSync{
			ID:           u.ID,
			VlessUUID:    u.VlessUUID,
			PreviousUUID: u.VlessUUID,
			Deleted:      true,
		})
	}
	tx = database.WithUserChange(tx, ids)
	if err := tx.Where("user_id IN ?", ids).Delete(&database.InternalSquadMember{}).Error; err != nil {
		return err
	}
	if err := tx.Where("id IN ?", ids).Delete(&database.UserTraffic{}).Error; err != nil {
		return err
	}
	if err := tx.Where("id IN ?", ids).Delete(&database.User{}).Error; err != nil {
		return err
	}
	return jobs.EnqueueUserBatch(tx, nodeUpdates)
}

func (s *Service) BulkExtendExpirationDate(ids []uint64, days int) error {
	if err := validDays(days); err != nil {
		return err
	}
	return s.updateSelectedBatches(ids, resetColumns, time.Now().UTC(), extendExpirationBatch(days))
}

func (s *Service) BulkAllExtendExpirationDate(days int) error {
	if err := validDays(days); err != nil {
		return err
	}
	return s.runMatchingBatches(context.Background(), allUsers, resetColumns, time.Now().UTC(), extendExpirationBatch(days), nil, nil)
}

func extendExpirationBatch(days int) userBatchUpdate {
	return func(tx *gorm.DB, users []database.User, _ time.Time) error {
		batchNow := time.Now().UTC()
		ids := make([]uint64, 0, len(users))
		var reactivated []uint64
		var nodeUpdates []jobs.UserSync
		for _, user := range users {
			ids = append(ids, user.ID)
			if user.Status == "EXPIRED" && user.ExpireAt.AddDate(0, 0, days).After(batchNow) {
				reactivated = append(reactivated, user.ID)
				nodeUpdates = append(nodeUpdates, jobs.UserSync{ID: user.ID, VlessUUID: user.VlessUUID})
			}
		}
		if err := database.WithUserChange(tx, ids).Model(&database.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
			"expire_at":  expirationUpdate(tx, users, days),
			"status":     gorm.Expr("CASE WHEN id IN ? THEN 'ACTIVE' ELSE status END", reactivated),
			"revision":   gorm.Expr("COALESCE(revision, 0) + 1"),
			"updated_at": batchNow,
		}).Error; err != nil {
			return err
		}
		return jobs.EnqueueUserBatch(tx, nodeUpdates)
	}
}

func expirationUpdate(tx *gorm.DB, users []database.User, days int) clause.Expr {
	if tx.Dialector.Name() == "postgres" {
		// Gowave uses UTC dates. Adding exact 24-hour intervals also works
		// when the database session's timezone has daylight-saving changes.
		return gorm.Expr("COALESCE(expire_at, '0001-01-01 00:00:00+00') + ?::integer * INTERVAL '24 hours'", days)
	}
	// SQLite date arithmetic would lose subsecond expiry precision.
	var expression strings.Builder
	expression.WriteString("CASE id")
	args := make([]interface{}, 0, 2*len(users))
	for _, user := range users {
		expression.WriteString(" WHEN ? THEN ?")
		args = append(args, user.ID, user.ExpireAt.AddDate(0, 0, days))
	}
	expression.WriteString(" ELSE expire_at END")
	return gorm.Expr(expression.String(), args...)
}

func (s *Service) BulkUpdate(ids []uint64, fields map[string]interface{}) error {
	return s.updateMany(ids, false, fields)
}

func (s *Service) BulkAllUpdate(fields map[string]interface{}) error {
	return s.updateMany(nil, true, fields)
}

func (s *Service) BulkUpdateSquads(ids []uint64, squads []string) error {
	return s.BulkUpdate(ids, map[string]interface{}{"activeInternalSquads": squads})
}

func prepareBulkFields(raw map[string]interface{}) (map[string]interface{}, []string, bool, string, bool, error) {
	fields, squads, hasSquads := normalizeUserFields(raw)
	var status string
	if value, present := fields["status"]; present {
		status, _ = value.(string)
		if !validStatus(status) {
			return nil, nil, false, "", false, fmt.Errorf("%w: invalid user status", errInvalidBulkInput)
		}
	}
	_, changesUUID := fields["vless_uuid"]
	_, changesTrojan := fields["trojan_password"]
	_, changesShadowsocks := fields["ss_password"]
	changesCredentials := changesUUID || changesTrojan || changesShadowsocks
	return fields, squads, hasSquads, status, changesCredentials, nil
}

func bulkUpdateColumns(status string, hasSquads, changesCredentials, reconcile bool) []string {
	columns := []string{"id"}
	if status != "" || hasSquads || changesCredentials || reconcile {
		columns = append(columns, "status", "vless_uuid")
	}
	if reconcile {
		columns = append(columns, "expire_at", "traffic_limit_bytes")
	}
	return columns
}

func (s *Service) updateMany(ids []uint64, all bool, raw map[string]interface{}) error {
	fields, squads, hasSquads, status, changesCredentials, err := prepareBulkFields(raw)
	if err != nil {
		return err
	}
	reconcile := needsStatusReconcile(fields)
	columns := bulkUpdateColumns(status, hasSquads, changesCredentials, reconcile)
	now := time.Now().UTC()
	update := func(tx *gorm.DB, users []database.User, instant time.Time) error {
		return updateFieldsBatch(tx, users, instant, fields, status, squads, hasSquads, changesCredentials)
	}
	if all {
		return s.runMatchingBatches(context.Background(), allUsers, columns, now, update, nil, nil)
	}
	return s.updateSelectedBatches(ids, columns, now, update)
}

func updateFieldsBatch(tx *gorm.DB, users []database.User, now time.Time, fields map[string]interface{}, status string, squads []string, hasSquads, changesCredentials bool) error {
	ids := make([]uint64, 0, len(users))
	var reactivatedIDs []uint64
	var nodeUpdates []jobs.UserSync
	for i := range users {
		user := &users[i]
		ids = append(ids, user.ID)
		wasActive := user.Status == "ACTIVE"
		isActive := wasActive
		if status != "" {
			isActive = status == "ACTIVE"
		} else if nextStatus, ok := reconcileStatusForUpdate(user, fields, now); ok {
			isActive = nextStatus == "ACTIVE"
			reactivatedIDs = append(reactivatedIDs, user.ID)
		}
		if wasActive != isActive || (isActive && (hasSquads || changesCredentials)) {
			entry := jobs.UserSync{ID: user.ID, VlessUUID: user.VlessUUID}
			if changesCredentials || (hasSquads && wasActive) {
				entry.PreviousUUID = user.VlessUUID
			}
			if newUUID, ok := fields["vless_uuid"].(string); ok {
				entry.VlessUUID = newUUID
			}
			nodeUpdates = append(nodeUpdates, entry)
		}
	}
	updates := maps.Clone(fields)
	updates["revision"] = gorm.Expr("COALESCE(revision, 0) + 1")
	updates["updated_at"] = now
	tx = database.WithUserChange(tx, ids)
	if err := tx.Model(&database.User{}).Where("id IN ?", ids).Updates(updates).Error; err != nil {
		return err
	}
	if len(reactivatedIDs) > 0 {
		if err := tx.Model(&database.User{}).Where("id IN ?", reactivatedIDs).Update("status", "ACTIVE").Error; err != nil {
			return err
		}
	}
	if hasSquads {
		if err := tx.Where("user_id IN ?", ids).Delete(&database.InternalSquadMember{}).Error; err != nil {
			return err
		}
		seen := make(map[string]bool, len(squads))
		for _, squad := range squads {
			if seen[squad] {
				continue
			}
			seen[squad] = true
			members := make([]database.InternalSquadMember, len(ids))
			for i, id := range ids {
				members[i] = database.InternalSquadMember{UserID: id, InternalSquadUUID: squad}
			}
			if err := tx.CreateInBatches(members, min(1000, bulkUserBatchSize(tx)/2)).Error; err != nil {
				return err
			}
		}
	}
	return jobs.EnqueueUserBatch(tx, nodeUpdates)
}
