package users

import (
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

// Expiry updates bind up to four values per user. Keep the database batches
// below each dialect's parameter limit independently of node RPC limits.
func bulkUserBatchSize(db *gorm.DB) int {
	if db.Dialector.Name() == "postgres" {
		return 10000
	}
	return 500
}

func (s *Service) BulkResetTraffic(ids []uint64) error {
	return s.updateSelectedBatches(ids, resetColumns, resetTrafficBatch)
}

func (s *Service) BulkAllResetTraffic() error {
	return s.updateMatchingBatches(allUsers, resetColumns, resetTrafficBatch)
}

var resetColumns = []string{"id", "status", "expire_at", "vless_uuid"}

// ResetTrafficByStrategy applies the calendar's UTC selection in the database.
func (s *Service) ResetTrafficByStrategy(strategy string, instant time.Time) error {
	return s.updateMatchingBatches(func(q *gorm.DB) *gorm.DB {
		q = q.Where("traffic_limit_strategy = ?", strategy)
		if strategy != "MONTH_ROLLING" {
			return q
		}
		instant = instant.UTC()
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
	}, resetColumns, resetTrafficBatch)
}

type userBatchUpdate func(*gorm.DB, []database.User, time.Time) error

func (s *Service) updateSelectedBatches(ids []uint64, columns []string, update userBatchUpdate) error {
	ids = slices.Clone(ids)
	slices.Sort(ids)
	return s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		for batch := range slices.Chunk(slices.Compact(ids), bulkUserBatchSize(tx)) {
			users, err := loadUserBatch(tx, byIDs(batch), columns)
			if err != nil {
				return err
			}
			if len(users) > 0 {
				if err := update(tx, users, now); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (s *Service) updateMatchingBatches(match func(*gorm.DB) *gorm.DB, columns []string, update userBatchUpdate) error {
	return s.db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		batchSize := bulkUserBatchSize(tx)
		var after uint64
		for {
			users, err := loadUserBatch(tx, func(q *gorm.DB) *gorm.DB {
				return match(q).Where("id > ?", after).Limit(batchSize)
			}, columns)
			if err != nil || len(users) == 0 {
				return err
			}
			if err := update(tx, users, now); err != nil {
				return err
			}
			if len(users) < batchSize {
				return nil
			}
			after = users[len(users)-1].ID
		}
	})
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

func resetTrafficBatch(tx *gorm.DB, users []database.User, now time.Time) error {
	ids := make([]uint64, 0, len(users))
	var reactivated []uint64
	var nodeUpdates []jobs.UserSync
	for i := range users {
		u := &users[i]
		ids = append(ids, u.ID)
		if u.Status == "LIMITED" && u.ExpireAt.After(now) {
			reactivated = append(reactivated, u.ID)
			nodeUpdates = append(nodeUpdates, jobs.UserSync{ID: u.ID, VlessUUID: u.VlessUUID})
		}
	}
	tx = database.WithUserChange(tx, ids)
	if err := tx.Model(&database.UserTraffic{}).Where("id IN ?", ids).Update("used_traffic_bytes", 0).Error; err != nil {
		return err
	}
	if err := tx.Model(&database.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
		"status":                   gorm.Expr("CASE WHEN id IN ? THEN 'ACTIVE' WHEN status = 'LIMITED' THEN 'EXPIRED' ELSE status END", reactivated),
		"last_traffic_reset_at":    now,
		"last_triggered_threshold": 0,
		"revision":                 gorm.Expr("COALESCE(revision, 0) + 1"),
		"updated_at":               now,
	}).Error; err != nil {
		return err
	}
	return jobs.EnqueueUserBatch(tx, nodeUpdates)
}

func (s *Service) BulkExtendExpirationDate(ids []uint64, days int) error {
	if err := validDays(days); err != nil {
		return err
	}
	return s.updateSelectedBatches(ids, resetColumns, extendExpirationBatch(days))
}

func (s *Service) BulkAllExtendExpirationDate(days int) error {
	if err := validDays(days); err != nil {
		return err
	}
	return s.updateMatchingBatches(allUsers, resetColumns, extendExpirationBatch(days))
}

func extendExpirationBatch(days int) userBatchUpdate {
	return func(tx *gorm.DB, users []database.User, now time.Time) error {
		ids := make([]uint64, 0, len(users))
		var reactivated []uint64
		var nodeUpdates []jobs.UserSync
		for _, user := range users {
			ids = append(ids, user.ID)
			if user.Status == "EXPIRED" && user.ExpireAt.AddDate(0, 0, days).After(now) {
				reactivated = append(reactivated, user.ID)
				nodeUpdates = append(nodeUpdates, jobs.UserSync{ID: user.ID, VlessUUID: user.VlessUUID})
			}
		}
		if err := database.WithUserChange(tx, ids).Model(&database.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
			"expire_at":  expirationUpdate(tx, users, days),
			"status":     gorm.Expr("CASE WHEN id IN ? THEN 'ACTIVE' ELSE status END", reactivated),
			"revision":   gorm.Expr("COALESCE(revision, 0) + 1"),
			"updated_at": now,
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

func (s *Service) updateMany(ids []uint64, all bool, raw map[string]interface{}) error {
	fields, squads, hasSquads := normalizeUserFields(raw)
	var status string
	if value, present := fields["status"]; present {
		status, _ = value.(string)
		if !validStatus(status) {
			return fmt.Errorf("invalid user status")
		}
	}
	_, changesUUID := fields["vless_uuid"]
	_, changesTrojan := fields["trojan_password"]
	_, changesShadowsocks := fields["ss_password"]
	changesCredentials := changesUUID || changesTrojan || changesShadowsocks
	columns := []string{"id"}
	if status != "" || hasSquads || changesCredentials {
		columns = append(columns, "status", "vless_uuid")
	}
	update := func(tx *gorm.DB, users []database.User, now time.Time) error {
		return updateFieldsBatch(tx, users, now, fields, status, squads, hasSquads, changesCredentials)
	}
	if all {
		return s.updateMatchingBatches(allUsers, columns, update)
	}
	return s.updateSelectedBatches(ids, columns, update)
}

func updateFieldsBatch(tx *gorm.DB, users []database.User, now time.Time, fields map[string]interface{}, status string, squads []string, hasSquads, changesCredentials bool) error {
	ids := make([]uint64, 0, len(users))
	var nodeUpdates []jobs.UserSync
	for _, user := range users {
		ids = append(ids, user.ID)
		wasActive := user.Status == "ACTIVE"
		isActive := wasActive
		if status != "" {
			isActive = status == "ACTIVE"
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
