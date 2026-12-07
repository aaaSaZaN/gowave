package cron

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gowave/config"
	"gowave/internal/database"
	"gowave/internal/jobs"
	"gowave/internal/logx"
	"gowave/internal/notify"
	"gowave/internal/users"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type UserSyncer interface {
	SyncUserToNodes(*database.User, *string)
	RemoveUserFromNodes(*database.User)
}

// Scheduler runs upstream's periodic tasks. Calendar tasks keep a cursor in
// scheduled_executions so a restart neither repeats nor skips a run: missed
// occurrences are caught up (bounded) the next time the scheduler ticks.
type Scheduler struct {
	db     *gorm.DB
	syncer UserSyncer
	cfg    *config.Config
	// nodeNotified mirrors upstream's in-memory TRAFFIC_NOTIFY latch.
	nodeNotified map[string]bool
	// nodeData formats a node for notifications; defaults to basic fields.
	nodeData func(*database.Node) interface{}
}

// SetNodeFormatter makes node events carry the API node payload.
func (s *Scheduler) SetNodeFormatter(format func(*database.Node) interface{}) { s.nodeData = format }

func New(db *gorm.DB, syncers ...UserSyncer) *Scheduler {
	s := &Scheduler{db: db, cfg: &config.Config{}, nodeNotified: map[string]bool{}}
	if len(syncers) > 0 {
		s.syncer = syncers[0]
	}
	return s
}

func (s *Scheduler) SetSyncer(syncer UserSyncer) { s.syncer = syncer }

// SetConfig supplies notification intervals and service switches.
func (s *Scheduler) SetConfig(cfg *config.Config) { s.cfg = cfg }

func (s *Scheduler) Start(ctx context.Context) {
	runner := *s
	runner.db = s.db.WithContext(ctx)
	s = &runner
	if err := s.Tick(time.Now().UTC()); err != nil {
		logx.Errorf("scheduler", "%v", err)
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			if err := s.Tick(now.UTC()); err != nil {
				logx.Errorf("scheduler", "%v", err)
			}
		}
	}
}

// calendarTask fires at the instants produced by latest(now); fn receives the
// instant being processed.
type calendarTask struct {
	name   string
	latest func(now time.Time) time.Time
	step   func(instant time.Time) time.Time
	fn     func(tx *gorm.DB, instant time.Time) error
	// maxCatchUp bounds how many missed instants are replayed.
	maxCatchUp int
	// frequent tasks log their runs at debug level only.
	frequent bool
	// runOnFirst fires immediately when a task has no previous cursor.
	runOnFirst bool
	// batched tasks manage their own short per-batch transactions and only
	// advance scheduled_executions after every batch succeeds.
	batched bool
}

func daily(hour, minute int) (func(time.Time) time.Time, func(time.Time) time.Time) {
	return func(now time.Time) time.Time {
			at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
			if at.After(now) {
				at = at.AddDate(0, 0, -1)
			}
			return at
		}, func(instant time.Time) time.Time {
			return instant.AddDate(0, 0, 1)
		}
}

func weekly(weekday time.Weekday, hour, minute int) (func(time.Time) time.Time, func(time.Time) time.Time) {
	return func(now time.Time) time.Time {
			at := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
			for at.Weekday() != weekday || at.After(now) {
				at = at.AddDate(0, 0, -1)
			}
			return at
		}, func(instant time.Time) time.Time {
			return instant.AddDate(0, 0, 7)
		}
}

func monthly(day, hour, minute int) (func(time.Time) time.Time, func(time.Time) time.Time) {
	return func(now time.Time) time.Time {
			at := time.Date(now.Year(), now.Month(), day, hour, minute, 0, 0, time.UTC)
			if at.After(now) {
				at = at.AddDate(0, -1, 0)
			}
			return at
		}, func(instant time.Time) time.Time {
			return instant.AddDate(0, 1, 0)
		}
}

func every(interval time.Duration) (func(time.Time) time.Time, func(time.Time) time.Time) {
	return func(now time.Time) time.Time { return now.Truncate(interval) },
		func(instant time.Time) time.Time { return instant.Add(interval) }
}

func (s *Scheduler) tasks() []calendarTask {
	var tasks []calendarTask
	add := func(name string, schedule func() (func(time.Time) time.Time, func(time.Time) time.Time), maxCatchUp int, fn func(*gorm.DB, time.Time) error) {
		latest, step := schedule()
		frequent := strings.HasPrefix(name, "notify/") || name == "service/clean-jobs"
		tasks = append(tasks, calendarTask{name: name, latest: latest, step: step, fn: fn, maxCatchUp: maxCatchUp, frequent: frequent})
	}
	if len(s.cfg.Notifications.BandwidthUsageThresholds) > 0 {
		// Check bandwidth thresholds before calendar resets clear user traffic.
		add("notify/threshold", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return every(5 * time.Minute) }, 1, s.thresholdNotifications)
		tasks[len(tasks)-1].runOnFirst = true
		tasks[len(tasks)-1].batched = true
	}
	add("reset/DAY", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return daily(0, 5) }, 1, s.resetStrategy("DAY"))
	tasks[len(tasks)-1].batched = true
	add("reset/MONTH_ROLLING", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return daily(0, 10) }, 31, s.resetStrategy("MONTH_ROLLING"))
	tasks[len(tasks)-1].batched = true
	add("reset/WEEK", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return weekly(time.Monday, 0, 15) }, 1, s.resetStrategy("WEEK"))
	tasks[len(tasks)-1].batched = true
	add("reset/MONTH", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return monthly(1, 0, 20) }, 1, s.resetStrategy("MONTH"))
	tasks[len(tasks)-1].batched = true
	add("reset/nodes", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return daily(1, 0) }, 31, s.resetNodes)
	add("crm/billing", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return daily(17, 0) }, 1, s.billingNotifications)
	add("service/clean-jobs", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return every(time.Hour) }, 1, jobs.Cleanup)
	if s.cfg.Service.CleanUsageHistory {
		add("service/clean-usage", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return weekly(time.Monday, 0, 30) }, 1, s.cleanUsage)
	}
	if s.cfg.Notifications.ExpirationNotifications != nil {
		add("notify/expiration", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return every(time.Minute) }, 1440, s.expirationNotifications)
	}
	if s.cfg.Notifications.NotConnectedAfterHours != nil {
		add("notify/not-connected", func() (func(time.Time) time.Time, func(time.Time) time.Time) { return every(10 * time.Minute) }, 144, s.notConnectedNotifications)
	}
	return tasks
}

// TaskNames lists the calendar tasks this configuration schedules.
func (s *Scheduler) TaskNames() []string {
	names := []string{"review/users", "review/nodes"}
	for _, task := range s.tasks() {
		names = append(names, task.name)
	}
	return names
}

// Tick runs the continuous checks and every calendar task that is due.
func (s *Scheduler) Tick(now time.Time) error {
	now = now.UTC()
	var errs []error
	if err := s.reviewUsers(now); err != nil {
		errs = append(errs, err)
	}
	if err := s.reviewNodes(); err != nil {
		errs = append(errs, err)
	}
	for _, task := range s.tasks() {
		if err := s.runCalendar(task, now); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", task.name, err))
		}
	}
	return errors.Join(errs...)
}

// runCalendar executes each missed instant after the stored cursor, one
// transaction per instant. A task seen for the first time only records its
// latest instant, so an imported database is not reset retroactively.
func (s *Scheduler) runCalendar(task calendarTask, now time.Time) error {
	latest := task.latest(now)
	id := "cursor/" + task.name
	var cursor database.ScheduledExecution
	err := s.db.Where("id = ?", id).First(&cursor).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		baseline := latest
		if task.runOnFirst {
			baseline = task.latest(latest.Add(-time.Nanosecond))
		}
		if err := s.db.Clauses(clause.OnConflict{DoNothing: true}).Create(&database.ScheduledExecution{ID: id, ExecutedAt: baseline}).Error; err != nil || !task.runOnFirst {
			return err
		}
		// A concurrent instance may have already executed this instant.
		return s.runCalendarTask(task, id, latest)
	}
	if err != nil {
		return err
	}
	next := task.step(cursor.ExecutedAt.UTC())
	if next.After(latest) {
		return nil
	}
	// Replay at most maxCatchUp of the most recent missed instants.
	var instants []time.Time
	for at := next; !at.After(latest); at = task.step(at) {
		instants = append(instants, at)
		if len(instants) > task.maxCatchUp {
			instants = instants[1:]
		}
	}
	for _, instant := range instants {
		if err := s.runCalendarTask(task, id, instant); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scheduler) runCalendarTask(task calendarTask, id string, instant time.Time) error {
	if task.batched {
		return s.runBatchedCalendarTask(task, id, instant)
	}
	started := time.Now()
	ran := false
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// The conditional update is the lock: a concurrent instance that
		// already advanced the cursor makes this a no-op.
		result := tx.Model(&database.ScheduledExecution{}).Where("id = ? AND executed_at < ?", id, instant).Update("executed_at", instant)
		if result.Error != nil || result.RowsAffected == 0 {
			return result.Error
		}
		ran = true
		return task.fn(tx, instant)
	})
	if err == nil && ran {
		log := logx.Infof
		if task.frequent {
			log = logx.Debugf
		}
		log("scheduler", "Task %s for %s done in %s", task.name, instant.Format("2006-01-02 15:04 UTC"), time.Since(started).Round(time.Millisecond))
	}
	return err
}

// runBatchedCalendarTask executes task.fn without holding an outer database
// transaction across every batch, so concurrent user updates are never blocked
// for an entire 200k-row reset. On failure, the cursor stays behind instant and
// the next tick resumes with idempotent batch predicates.
func (s *Scheduler) runBatchedCalendarTask(task calendarTask, id string, instant time.Time) error {
	started := time.Now()
	ctx := s.db.Statement.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if s.db.Dialector.Name() == "postgres" {
		// Session-scoped advisory locks must use a dedicated session rather than
		// the request pool so PgBouncer transaction pooling cannot split lock/unlock.
		lockCtx, cancelLock := context.WithTimeout(ctx, 5*time.Second)
		conn, err := database.OpenPostgresSession(lockCtx, s.db)
		cancelLock()
		if err != nil {
			return err
		}
		if conn != nil {
			var acquired bool
			if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtext(current_schema()), hashtext($1))`, id).Scan(&acquired); err != nil {
				closeCtx, cancelClose := context.WithTimeout(context.Background(), 2*time.Second)
				_ = conn.Close(closeCtx)
				cancelClose()
				return err
			}
			defer func() {
				unlockCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
				if acquired {
					_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtext(current_schema()), hashtext($1))`, id)
				}
				_ = conn.Close(unlockCtx)
				cancel()
			}()
			if !acquired {
				return nil
			}
		}
	}
	var cursor database.ScheduledExecution
	if err := s.db.Where("id = ?", id).First(&cursor).Error; err != nil {
		return err
	}
	if !cursor.ExecutedAt.UTC().Before(instant.UTC()) {
		return nil
	}
	if err := task.fn(s.db, instant); err != nil {
		return err
	}
	result := s.db.Model(&database.ScheduledExecution{}).Where("id = ? AND executed_at < ?", id, instant).Update("executed_at", instant)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		log := logx.Infof
		if task.frequent {
			log = logx.Debugf
		}
		log("scheduler", "Task %s for %s done in %s", task.name, instant.Format("2006-01-02 15:04 UTC"), time.Since(started).Round(time.Millisecond))
	}
	return nil
}

// reviewUsers applies upstream's FIND_EXPIRED_USERS and
// FIND_EXCEEDED_TRAFFIC_USAGE_USERS; above 10,000 users events are skipped.
func (s *Scheduler) reviewUsers(now time.Time) error {
	svc := users.NewService(s.db)
	expirable := func(q *gorm.DB) *gorm.DB {
		return q.Where("users.status IN ? AND users.expire_at < ?", []string{"ACTIVE", "LIMITED"}, now)
	}
	var expired []uint64
	if err := expirable(s.db.Model(&database.User{})).Pluck("id", &expired).Error; err != nil {
		return err
	}
	if len(expired) > 0 {
		logx.Infof("scheduler", "%d user(s) expired", len(expired))
		if err := svc.SetStatusFor(expired, "EXPIRED", len(expired) < 10000, expirable); err != nil {
			return err
		}
	}
	overLimit := func(q *gorm.DB) *gorm.DB {
		return q.Where(`users.status = 'ACTIVE' AND users.traffic_limit_bytes > 0 AND EXISTS (
			SELECT 1 FROM user_traffic WHERE user_traffic.id = users.id AND user_traffic.used_traffic_bytes >= users.traffic_limit_bytes
		)`)
	}
	var limited []uint64
	if err := overLimit(s.db.Model(&database.User{})).Pluck("id", &limited).Error; err != nil {
		return err
	}
	if len(limited) > 0 {
		logx.Infof("scheduler", "%d user(s) reached their traffic limit", len(limited))
		return svc.SetStatusFor(limited, "LIMITED", len(limited) < 10000, overLimit)
	}
	return nil
}

// thresholdNotifications raises last_triggered_threshold to the highest
// crossed percentage and notifies once per crossing, committing each batch
// independently so row locks are short-lived.
func (s *Scheduler) thresholdNotifications(db *gorm.DB, _ time.Time) error {
	type candidate struct {
		ID        uint64
		Threshold int
	}
	percentages := slices.Clone(s.cfg.Notifications.BandwidthUsageThresholds)
	slices.Sort(percentages)
	var highest strings.Builder
	highest.WriteString("CASE")
	var thresholdArgs []interface{}
	for _, percentage := range slices.Backward(slices.Compact(percentages)) {
		if percentage <= 0 {
			continue
		}
		highest.WriteString(` WHEN COALESCE(users.last_triggered_threshold, 0) < ? AND
			CAST(ut.used_traffic_bytes AS DOUBLE PRECISION) >= CAST(users.traffic_limit_bytes AS DOUBLE PRECISION) * ? / 100.0
			THEN CAST(? AS BIGINT)`)
		thresholdArgs = append(thresholdArgs, percentage, float64(percentage), percentage)
	}
	if len(thresholdArgs) == 0 {
		return nil
	}
	highest.WriteString(" ELSE 0 END")
	threshold := highest.String()

	const (
		batchSize     = 5000
		maxTxAttempts = 3
		lockTimeout   = 5 * time.Second
	)
	now := time.Now().UTC()
	var after uint64
	totalNotified := 0
	for {
		var count int
		var lastID uint64
		var err error
		for attempt := 1; attempt <= maxTxAttempts; attempt++ {
			err = db.Transaction(func(tx *gorm.DB) error {
				if lockErr := database.SetLocalLockTimeout(tx, lockTimeout); lockErr != nil {
					return lockErr
				}
				var rows []candidate
				query := tx.Table("users").Select("users.id, "+threshold+" AS threshold", thresholdArgs...).
					Joins("JOIN user_traffic ut ON ut.id = users.id").
					Where("users.status = 'ACTIVE' AND users.traffic_limit_bytes > 0 AND users.id > ?", after).
					Where("("+threshold+") > 0", thresholdArgs...).Order("users.id").Limit(batchSize)
				if tx.Dialector.Name() == "postgres" {
					query = query.Clauses(clause.Locking{Strength: "UPDATE", Table: clause.Table{Name: "users"}})
				}
				if err := query.Scan(&rows).Error; err != nil {
					return err
				}
				count = len(rows)
				if count == 0 {
					return nil
				}
				pair := "(?, ?)"
				if tx.Dialector.Name() == "postgres" {
					pair = "(?::bigint, ?::integer)"
				}
				values := make([]interface{}, 0, count*2+1)
				batchIDs := make([]uint64, 0, count)
				for _, row := range rows {
					values = append(values, row.ID, row.Threshold)
					batchIDs = append(batchIDs, row.ID)
				}
				values = append(values, now)
				update := `WITH pending(id, threshold) AS (VALUES ` + strings.Repeat(pair+",", count-1) + pair + `)
					UPDATE users SET last_triggered_threshold = pending.threshold, updated_at = ?
					FROM pending WHERE users.id = pending.id`
				if err := database.WithUserChange(tx, batchIDs).Exec(update, values...).Error; err != nil {
					return err
				}
				lastID = batchIDs[count-1]
				return users.EmitForUsers(tx, batchIDs, "user.bandwidth_usage_threshold_reached", nil, totalNotified+count >= 500)
			})
			if err == nil || !database.IsRetryableTransactionError(err) || attempt == maxTxAttempts {
				break
			}
			time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
		}
		if err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		totalNotified += count
		if count < batchSize {
			return nil
		}
		after = lastID
	}
}

func (s *Scheduler) expirationNotifications(tx *gorm.DB, instant time.Time) error {
	for _, hours := range s.cfg.Notifications.ExpirationNotifications {
		target := instant.Add(-time.Duration(hours) * time.Hour)
		var ids []uint64
		if err := tx.Model(&database.User{}).Where("expire_at >= ? AND expire_at < ?", target, target.Add(time.Minute)).Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		if err := users.EmitForUsers(tx, ids, "user.expiration", map[string]int{"expiration": hours}, len(ids) >= 500); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scheduler) notConnectedNotifications(tx *gorm.DB, instant time.Time) error {
	for _, hours := range s.cfg.Notifications.NotConnectedAfterHours {
		end := instant.Add(-time.Duration(hours) * time.Hour)
		var ids []uint64
		if err := tx.Table("users").Joins("JOIN user_traffic ON user_traffic.id = users.id").
			Where("users.status = 'ACTIVE' AND user_traffic.first_connected_at IS NULL AND user_traffic.online_at IS NULL AND users.created_at >= ? AND users.created_at < ?", end.Add(-10*time.Minute), end).
			Pluck("users.id", &ids).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			continue
		}
		if err := users.EmitForUsers(tx, ids, "user.not_connected", map[string]int{"notConnectedAfterHours": hours}, len(ids) >= 500); err != nil {
			return err
		}
	}
	return nil
}

func (s *Scheduler) resetStrategy(strategy string) func(*gorm.DB, time.Time) error {
	return func(tx *gorm.DB, instant time.Time) error {
		return users.NewService(tx).ResetTrafficByStrategy(strategy, instant)
	}
}

func (s *Scheduler) resetNodes(tx *gorm.DB, instant time.Time) error {
	lastDay := time.Date(instant.Year(), instant.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
	var nodes []database.Node
	query := tx.Where("is_traffic_tracking_active = ?", true)
	if instant.Day() == lastDay {
		// On a short month's last day, also reset nodes scheduled for later days.
		query = query.Where("traffic_reset_day >= ?", lastDay)
	} else {
		query = query.Where("traffic_reset_day = ?", instant.Day())
	}
	if err := query.Find(&nodes).Error; err != nil {
		return err
	}
	for _, node := range nodes {
		logx.Infof("scheduler", "Resetting traffic of node %s (%s)", node.Name, node.UUID)
		if err := tx.Model(&node).Updates(map[string]interface{}{"traffic_used_bytes": 0, "traffic_tracking_start": "period"}).Error; err != nil {
			return err
		}
		delete(s.nodeNotified, node.UUID)
		if err := jobs.EnqueueNode(tx, node.UUID, "node-start"); err != nil {
			return err
		}
	}
	return nil
}

// reviewNodes emits node.traffic_notify once per crossing of notifyPercent.
func (s *Scheduler) reviewNodes() error {
	var nodes []database.Node
	if err := s.db.Where("is_disabled = ? AND is_traffic_tracking_active = ? AND notify_percent > 0 AND traffic_limit_bytes > 0", false, true).Find(&nodes).Error; err != nil {
		return err
	}
	for i := range nodes {
		node := &nodes[i]
		percent := float64(node.TrafficUsedBytes) * 100 / float64(node.TrafficLimitBytes)
		switch {
		case percent >= float64(node.NotifyPercent) && !s.nodeNotified[node.UUID]:
			s.nodeNotified[node.UUID] = true
			var data interface{} = basicNodeData(node)
			if s.nodeData != nil {
				data = s.nodeData(node)
			}
			if err := notify.Emit(s.db, notify.Event{Name: "node.traffic_notify", Data: data}); err != nil {
				return err
			}
		case percent < float64(node.NotifyPercent):
			delete(s.nodeNotified, node.UUID)
		}
	}
	return nil
}

// basicNodeData carries the fields the node templates read.
func basicNodeData(node *database.Node) map[string]interface{} {
	port := 0
	if node.Port != nil {
		port = *node.Port
	}
	return map[string]interface{}{
		"uuid": node.UUID, "name": node.Name, "address": node.Address, "port": port,
		"trafficUsedBytes": node.TrafficUsedBytes, "trafficLimitBytes": node.TrafficLimitBytes,
		"trafficResetDay": node.TrafficResetDay, "notifyPercent": node.NotifyPercent,
		"isTrafficTrackingActive": node.IsTrafficTrackingActive, "countryCode": node.CountryCode,
	}
}

var billingWindows = []struct {
	event string
	days  int
}{
	{"crm.infra_billing_node_payment_in_7_days", 7},
	{"crm.infra_billing_node_payment_in_48hrs", 2},
	{"crm.infra_billing_node_payment_in_24hrs", 1},
	{"crm.infra_billing_node_payment_due_today", 0},
	{"crm.infra_billing_node_payment_overdue_24hrs", -1},
	{"crm.infra_billing_node_payment_overdue_48hrs", -2},
	{"crm.infra_billing_node_payment_overdue_7_days", -7},
}

func (s *Scheduler) billingNotifications(tx *gorm.DB, instant time.Time) error {
	day := time.Date(instant.Year(), instant.Month(), instant.Day(), 0, 0, 0, 0, time.UTC)
	for _, window := range billingWindows {
		from := day.AddDate(0, 0, window.days)
		var rows []struct {
			NodeName      string
			LoginURL      *string
			ProviderName  string
			NextBillingAt time.Time
		}
		if err := tx.Table("infra_billing_nodes AS ibn").
			Joins("LEFT JOIN nodes AS n ON n.uuid = ibn.node_uuid").
			Joins("JOIN infra_providers AS ip ON ip.uuid = ibn.provider_uuid").
			Select("COALESCE(n.name, ibn.name) AS node_name, ip.login_url, ip.name AS provider_name, ibn.next_billing_at").
			Where("ibn.next_billing_at >= ? AND ibn.next_billing_at < ?", from, from.AddDate(0, 0, 1)).
			Order("ibn.next_billing_at").Scan(&rows).Error; err != nil {
			return err
		}
		for _, row := range rows {
			login := "https://docs.rw"
			if row.LoginURL != nil && *row.LoginURL != "" {
				login = *row.LoginURL
			}
			if err := notify.Emit(tx, notify.Event{Name: window.event, Data: map[string]interface{}{
				"nodeName": row.NodeName, "providerName": row.ProviderName, "loginUrl": login,
				"nextBillingAt": row.NextBillingAt.UTC().Format("2006-01-02T15:04:05.000Z"),
			}}); err != nil {
				return err
			}
		}
	}
	return nil
}

// cleanUsage keeps whole UTC days of per-user usage history.
func (s *Scheduler) cleanUsage(tx *gorm.DB, instant time.Time) error {
	days := s.cfg.Service.UsageHistoryRetentionDays
	if days == 0 {
		days = config.DefaultUsageHistoryRetentionDays
	}
	cutoff := instant.UTC().Truncate(24*time.Hour).AddDate(0, 0, -days)
	return tx.Where("created_at < ?", cutoff).Delete(&database.NodesUserUsageHistory{}).Error
}
