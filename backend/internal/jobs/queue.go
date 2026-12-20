// Package jobs provides a transactional outbox and bounded, leased workers.
package jobs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gowave/internal/database"
	"gowave/internal/logx"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

const (
	DefaultLeaseDuration     = 2 * time.Minute
	defaultJobTimeout        = 90 * time.Second
	defaultHeartbeatInterval = 40 * time.Second
)

// ErrLeaseLost is returned when a worker discovers its job lease expired or
// was taken over by another worker.
var ErrLeaseLost = errors.New("job lease lost")

var lastRevision atomic.Uint64

// NextRevision returns a strictly increasing revision suitable for deduplicated
// job IDs so two rapid enqueues within the same clock tick never collide.
func NextRevision() uint64 {
	now := uint64(time.Now().UTC().UnixNano())
	for {
		prev := lastRevision.Load()
		next := max(now, prev+1)
		if lastRevision.CompareAndSwap(prev, next) {
			return next
		}
	}
}

type Handler func(context.Context, *database.Job) error

// RetryAfterError asks the queue to retry no earlier than Delay, for example
// when a remote API answers 429 with Retry-After.
type RetryAfterError struct {
	Err   error
	Delay time.Duration
}

func (e *RetryAfterError) Error() string { return e.Err.Error() }
func (e *RetryAfterError) Unwrap() error { return e.Err }

// PermanentError fails a job at once instead of retrying it.
type PermanentError struct{ Err error }

func (e *PermanentError) Error() string { return e.Err.Error() }
func (e *PermanentError) Unwrap() error { return e.Err }

func Permanent(err error) error { return &PermanentError{Err: err} }

type handlerSpec struct {
	fn        Handler
	timeout   time.Duration
	heartbeat bool
}

type Queue struct {
	db                *gorm.DB
	handlers          map[string]handlerSpec
	leaseDuration     time.Duration
	heartbeatInterval time.Duration
}

func New(db *gorm.DB) *Queue {
	return &Queue{
		db:                db,
		handlers:          make(map[string]handlerSpec),
		leaseDuration:     DefaultLeaseDuration,
		heartbeatInterval: defaultHeartbeatInterval,
	}
}

// Register is called before Start; handlers remain immutable while workers run.
func (q *Queue) Register(kind string, handler Handler) {
	q.handlers[kind] = handlerSpec{fn: handler, timeout: defaultJobTimeout}
}

// RegisterLongRunning registers a handler with a custom deadline. When heartbeat
// is true, the queue periodically extends lease_until and cancels the job's
// context if ownership is lost.
func (q *Queue) RegisterLongRunning(kind string, timeout time.Duration, heartbeat bool, handler Handler) {
	if timeout <= 0 {
		timeout = defaultJobTimeout
	}
	q.handlers[kind] = handlerSpec{fn: handler, timeout: timeout, heartbeat: heartbeat}
}

func Enqueue(tx *gorm.DB, kind, entity, target string, revision uint64, payload interface{}) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	record := pendingJob(kind, entity, target, revision, string(data), time.Now().UTC())
	return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&record).Error
}

func pendingJob(kind, entity, target string, revision uint64, payload string, now time.Time) database.Job {
	return database.Job{ID: ID(kind, entity, target, revision), Kind: kind, EntityID: entity, Target: target, Revision: revision,
		Payload: payload, State: "pending", AvailableAt: now, CreatedAt: now, UpdatedAt: now}
}

func ID(kind, entity, target string, revision uint64) string {
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%d", kind, entity, target, revision)))
	return hex.EncodeToString(digest[:])
}

// A claim increments attempts. A renewal changes only the lease timestamp.
// Both must match so a late worker cannot publish into another attempt.
func ownedJob(db *gorm.DB, job *database.Job, now time.Time, leases []time.Time) *gorm.DB {
	return db.Model(&database.Job{}).
		Where("id = ? AND state = 'running' AND attempts = ? AND lease_until IN ? AND lease_until > ?",
			job.ID, job.Attempts, leases, now)
}

// SaveResult publishes progress or a result only while the worker owns its lease.
func SaveResult(db *gorm.DB, job *database.Job, result interface{}) error {
	if job == nil || job.LeaseUntil == nil {
		return ErrLeaseLost
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	res := ownedJob(db, job, time.Now().UTC(), []time.Time{*job.LeaseUntil}).Update("result", string(data))
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return ErrLeaseLost
	}
	return nil
}

// Checkpoint atomically saves progress and extends the job lease inside tx.
// On commit the caller should replace job.LeaseUntil with the returned timestamp.
// A false ok means the lease was lost and the caller should abort the transaction.
func Checkpoint(tx *gorm.DB, job *database.Job, result interface{}, extend time.Duration) (time.Time, bool, error) {
	if job == nil || job.LeaseUntil == nil {
		return time.Time{}, false, ErrLeaseLost
	}
	if extend <= 0 {
		extend = DefaultLeaseDuration
	}
	data, err := json.Marshal(result)
	if err != nil {
		return time.Time{}, false, err
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	if !job.LeaseUntil.After(now) {
		return time.Time{}, false, nil
	}
	nextLease := now.Add(extend)
	if !nextLease.After(*job.LeaseUntil) {
		nextLease = job.LeaseUntil.Add(time.Microsecond)
	}
	res := ownedJob(tx, job, now, []time.Time{*job.LeaseUntil}).Updates(map[string]interface{}{
		"result":      string(data),
		"lease_until": nextLease,
		"updated_at":  now,
	})
	if res.Error != nil {
		return time.Time{}, false, res.Error
	}
	return nextLease, res.RowsAffected == 1, nil
}

type UserSync struct {
	ID           uint64 `json:"id"`
	VlessUUID    string `json:"vlessUuid"`
	PreviousUUID string `json:"previousUuid"`
	Deleted      bool   `json:"deleted"`
}

const (
	UserSyncBulk     = "user-sync-bulk"
	MaxUserSyncBatch = 1000
)

// EnqueueUserBatch records one job per target for a bounded set of access changes.
func EnqueueUserBatch(tx *gorm.DB, users []UserSync) error {
	if len(users) == 0 {
		return nil
	}
	var targets []string
	if err := tx.Model(&database.Node{}).Where("is_disabled = ?", false).Pluck("uuid", &targets).Error; err != nil || len(targets) == 0 {
		return err
	}
	now := time.Now().UTC()
	for batch := range slices.Chunk(users, MaxUserSyncBatch) {
		if err := enqueueUserSyncBatch(tx, targets, batch, now); err != nil {
			return err
		}
	}
	return nil
}

func enqueueUserSyncBatch(tx *gorm.DB, targets []string, users []UserSync, now time.Time) error {
	data, err := json.Marshal(users)
	if err != nil {
		return err
	}
	payload := string(data)
	from, through := users[0].ID, users[0].ID
	for _, user := range users[1:] {
		from = min(from, user.ID)
		through = max(through, user.ID)
	}
	entity := fmt.Sprintf("%d-%d", from, through)
	revision := NextRevision()
	batch := make([]database.Job, len(targets))
	for i, target := range targets {
		batch[i] = pendingJob(UserSyncBulk, entity, target, revision, payload, now)
		batch[i].UserIDFrom = &from
		batch[i].UserIDThrough = &through
	}
	return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(batch, 64).Error
}

func EnqueueUser(tx *gorm.DB, user *database.User, previous *string, deleted bool) error {
	var targets []string
	if err := tx.Model(&database.Node{}).Where("is_disabled = ?", false).Pluck("uuid", &targets).Error; err != nil {
		return err
	}
	payload := UserSync{ID: user.ID, VlessUUID: user.VlessUUID, Deleted: deleted}
	if previous != nil {
		payload.PreviousUUID = *previous
	}
	revision := user.Revision
	if revision == 0 {
		revision = uint64(user.UpdatedAt.UnixNano())
	}
	for _, target := range targets {
		if err := Enqueue(tx, "user-sync", strconv.FormatUint(user.ID, 10), target, revision, payload); err != nil {
			return err
		}
	}
	return nil
}

func EnqueueNode(tx *gorm.DB, nodeUUID, kind string) error {
	return Enqueue(tx, kind, nodeUUID, nodeUUID, NextRevision(), map[string]string{"uuid": nodeUUID})
}

const (
	completedRetention = 24 * time.Hour
	failedRetention    = 7 * 24 * time.Hour
)

func claimable(tx *gorm.DB, now time.Time) *gorm.DB {
	// Only two bulk jobs with known, disjoint ranges can run together. A
	// node restart, full resync, per-user job or old bulk job is exclusive.
	return tx.Model(&database.Job{}).
		Where("state IN ('pending', 'running') AND available_at <= ? AND (state = 'pending' OR (state = 'running' AND lease_until <= ?))", now, now).
		Where(`NOT EXISTS (SELECT 1 FROM jobs busy
			WHERE busy.target = jobs.target AND busy.id <> jobs.id AND busy.state = 'running' AND busy.lease_until > ?
			AND CASE WHEN busy.kind = ? AND jobs.kind = ?
				AND busy.user_id_from IS NOT NULL AND busy.user_id_through IS NOT NULL
				AND jobs.user_id_from IS NOT NULL AND jobs.user_id_through IS NOT NULL
			THEN busy.user_id_from <= jobs.user_id_through AND jobs.user_id_from <= busy.user_id_through
			ELSE TRUE END)`, now, UserSyncBulk, UserSyncBulk)
}

// Cleanup removes terminal jobs based on their last state change. Pending and
// running jobs are retained regardless of age.
func Cleanup(tx *gorm.DB, now time.Time) error {
	return tx.Where("(state = ? AND updated_at < ?) OR (state = ? AND updated_at < ?)",
		"completed", now.UTC().Add(-completedRetention), "failed", now.UTC().Add(-failedRetention)).
		Delete(&database.Job{}).Error
}

func (q *Queue) claim() (*database.Job, error) {
	var job database.Job
	now := time.Now().UTC().Truncate(time.Microsecond)
	err := q.db.Transaction(func(tx *gorm.DB) error {
		// The state IN clause matches idx_jobs_ready, so the claim reads jobs
		// in queue order and stops at the first one it can take.
		query := claimable(tx, now).Order("created_at ASC, id ASC")
		if tx.Dialector.Name() == "postgres" {
			query = query.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"})
		}
		if err := query.First(&job).Error; err != nil {
			return err
		}
		if tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(current_schema()), hashtext(?))", job.Target).Error; err != nil {
				return err
			}
			var available int64
			if err := claimable(tx, now).Where("jobs.id = ?", job.ID).Count(&available).Error; err != nil {
				return err
			}
			if available == 0 {
				return gorm.ErrRecordNotFound
			}
		}
		leaseDur := q.leaseDuration
		if leaseDur <= 0 {
			leaseDur = DefaultLeaseDuration
		}
		// Waiting for the target lock must not consume the worker's lease.
		now = time.Now().UTC().Truncate(time.Microsecond)
		lease := now.Add(leaseDur).Truncate(time.Microsecond)
		result := tx.Model(&database.Job{}).Where("id = ? AND (state = 'pending' OR (state = 'running' AND lease_until <= ?))", job.ID, now).Updates(map[string]interface{}{"state": "running", "lease_until": lease, "attempts": gorm.Expr("attempts + 1"), "updated_at": now})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return gorm.ErrRecordNotFound
		}
		job.Attempts++
		job.State = "running"
		job.LeaseUntil = &lease
		return nil
	})
	return &job, err
}

// RunOne runs the next due job; the error is the job's own failure or a
// database error.
func (q *Queue) RunOne(ctx context.Context) (bool, error) {
	worked, jobErr, err := q.runOne(ctx)
	if err == nil {
		err = jobErr
	}
	return worked, err
}

// heartbeat owns the renewal state until the handler stops it. Only an
// acknowledged renewal can extend the deadline for running the handler.
func (q *Queue) heartbeat(ctx context.Context, cancel context.CancelFunc, job database.Job, stop <-chan struct{}) []time.Time {
	interval := q.heartbeatInterval
	if interval <= 0 {
		interval = defaultHeartbeatInterval
	}
	duration := q.leaseDuration
	if duration <= 0 {
		duration = DefaultLeaseDuration
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	leases := []time.Time{*job.LeaseUntil}
	deadline := time.NewTimer(time.Until(leases[0]))
	defer deadline.Stop()
	for {
		select {
		case <-stop:
			return leases
		case <-ctx.Done():
			return leases
		case <-deadline.C:
			cancel()
			return nil
		case <-ticker.C:
		}

		now := time.Now().UTC().Truncate(time.Microsecond)
		if !leases[0].After(now) {
			cancel()
			return nil
		}
		next := now.Add(duration).Truncate(time.Microsecond)
		if last := leases[len(leases)-1]; !next.After(last) {
			next = last.Add(time.Microsecond)
		}
		renewCtx, release := context.WithDeadline(ctx, leases[0])
		res := ownedJob(q.db.WithContext(renewCtx), &job, now, leases).
			Updates(map[string]any{"lease_until": next, "updated_at": now})
		release()
		if res.Error != nil {
			// COMMIT may have succeeded even if its reply was lost. The next
			// conditional write can match either outcome of this attempt only.
			leases = append(leases, next)
			if ctx.Err() == nil {
				logx.Warnf("jobs", "Job %s %s lease renewal error: %v", job.Kind, shortID(job.ID), res.Error)
			}
			continue
		}
		if res.RowsAffected != 1 {
			cancel()
			return nil
		}
		leases = append(leases[:0], next)
		deadline.Reset(time.Until(next))
	}
}

func (q *Queue) execute(ctx context.Context, job *database.Job, spec handlerSpec) (leases []time.Time, err error) {
	workCtx, cancel := context.WithTimeout(ctx, spec.timeout)
	defer cancel()
	if spec.heartbeat {
		stop := make(chan struct{})
		done := make(chan []time.Time)
		go func(claim database.Job) {
			done <- q.heartbeat(workCtx, cancel, claim, stop)
		}(*job)
		// Join an in-flight renewal before cancelling its SQL context, even
		// when the handler panics. The goroutine never mutates the handler's job.
		defer func() {
			close(stop)
			leases = <-done
		}()
	}
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("worker panic: %v", value)
		}
	}()
	err = spec.fn(workCtx, job)
	return
}

// runOne separates the job's failure, which it logs, from queue errors.
func (q *Queue) runOne(ctx context.Context) (bool, error, error) {
	job, err := q.claim()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil, nil
	}
	if err != nil {
		return false, nil, err
	}
	started := time.Now()
	spec, ok := q.handlers[job.Kind]
	var leases []time.Time
	if !ok {
		err = fmt.Errorf("unsupported job kind %s", job.Kind)
	} else {
		leases, err = q.execute(ctx, job, spec)
	}
	if !spec.heartbeat {
		// A batch handler may have advanced the lease with Checkpoint.
		leases = []time.Time{*job.LeaseUntil}
	}
	if len(leases) == 0 || errors.Is(err, ErrLeaseLost) {
		logx.Warnf("jobs", "Job %s %s (%s) lost lease during execution", job.Kind, shortID(job.ID), job.Target)
		return true, ErrLeaseLost, nil
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	updates := map[string]interface{}{"state": "completed", "lease_until": nil, "last_error": "", "updated_at": now}
	state := "completed"
	var delay time.Duration
	if err != nil {
		state = "pending"
		var permanent *PermanentError
		if job.Attempts >= 10 || errors.As(err, &permanent) {
			state = "failed"
		}
		shift := job.Attempts
		if shift > 9 {
			shift = 9
		}
		delay = time.Duration(1<<shift) * time.Second
		if delay > 5*time.Minute {
			delay = 5 * time.Minute
		}
		var retryAfter *RetryAfterError
		if errors.As(err, &retryAfter) && retryAfter.Delay > delay {
			delay = retryAfter.Delay
		}
		updates["state"], updates["last_error"], updates["available_at"] = state, err.Error(), now.Add(delay)
	}
	result := ownedJob(q.db, job, now, leases).Updates(updates)
	if result.Error != nil {
		return true, err, result.Error
	}
	if result.RowsAffected != 1 {
		logx.Warnf("jobs", "Job %s %s (%s) lost lease before finalization", job.Kind, shortID(job.ID), job.Target)
		return true, ErrLeaseLost, nil
	}
	if err != nil {
		if state == "failed" {
			logx.Errorf("jobs", "Job %s %s (%s) failed after %d attempt(s), giving up: %v", job.Kind, shortID(job.ID), job.Target, job.Attempts, err)
		} else if job.Attempts == 1 {
			// A node that is down fails every queued job for it; the first
			// failure and the final one are enough for the log.
			logx.Warnf("jobs", "Job %s %s (%s) failed, retry in %s: %v", job.Kind, shortID(job.ID), job.Target, delay, err)
		} else {
			logx.Debugf("jobs", "Job %s %s (%s) failed, attempt %d, retry in %s: %v", job.Kind, shortID(job.ID), job.Target, job.Attempts, delay, err)
		}
	} else {
		logx.Debugf("jobs", "Job %s %s (%s) done in %s", job.Kind, shortID(job.ID), job.Target, time.Since(started).Round(time.Millisecond))
	}
	return true, err, nil
}

// shortID keeps log lines readable; job IDs are hex digests.
func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (q *Queue) Start(ctx context.Context, workers int) {
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			timer := time.NewTicker(time.Second)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				default:
				}
				worked, _, err := q.runOne(ctx)
				if err != nil && ctx.Err() == nil {
					logx.Errorf("jobs", "Job queue: %v", err)
				}
				if worked {
					continue
				}
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
			}
		}()
	}
	wg.Wait()
}
