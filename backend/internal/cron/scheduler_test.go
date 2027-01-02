package cron

import (
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gowave/config"
	"gowave/internal/database"
	"gowave/internal/notify"
	"gowave/internal/testdb"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func testDB(t *testing.T) *gorm.DB { return testdb.Open(t) }

func TestScheduledJobRetentionPreservesActiveAndRecentJobs(t *testing.T) {
	db := testDB(t)
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)
	for _, job := range []database.Job{
		{ID: "old-completed", State: "completed", UpdatedAt: now.Add(-25 * time.Hour)},
		{ID: "recent-completed", State: "completed", UpdatedAt: now.Add(-23 * time.Hour)},
		{ID: "old-failed", State: "failed", UpdatedAt: now.Add(-8 * 24 * time.Hour)},
		{ID: "recent-failed", State: "failed", UpdatedAt: now.Add(-6 * 24 * time.Hour)},
		{ID: "pending", State: "pending", UpdatedAt: now.Add(-30 * 24 * time.Hour)},
		{ID: "running", State: "running", UpdatedAt: now.Add(-30 * 24 * time.Hour)},
	} {
		if err := db.Create(&job).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := New(db)
	if err := s.Tick(now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := s.Tick(now); err != nil {
		t.Fatal(err)
	}
	var remaining []string
	if err := db.Model(&database.Job{}).Order("id").Pluck("id", &remaining).Error; err != nil {
		t.Fatal(err)
	}
	if strings.Join(remaining, ",") != "pending,recent-completed,recent-failed,running" {
		t.Fatalf("remaining jobs: %v", remaining)
	}
}

func TestUsageCleanupKeepsRecentHistory(t *testing.T) {
	for _, test := range []struct {
		name string
		days int
		want int
	}{{"default", 0, 3}, {"custom", 7, 2}} {
		t.Run(test.name, func(t *testing.T) {
			db := testDB(t)
			monday := time.Date(2026, time.November, 30, 0, 0, 0, 0, time.UTC)
			userID := addUser(t, db, "retained-usage", "ACTIVE", "NO_RESET", monday.AddDate(0, 1, 0), 0, 0)
			node := database.Node{UUID: "usage-node", Name: "usage-node", Address: "example.com"}
			if err := db.Create(&node).Error; err != nil {
				t.Fatal(err)
			}
			for _, age := range []int{0, 7, 14, 15} {
				row := database.NodesUserUsageHistory{NodeID: node.ID, UserID: userID, CreatedAt: monday.AddDate(0, 0, -age), TotalBytes: 100}
				if err := db.Create(&row).Error; err != nil {
					t.Fatal(err)
				}
			}
			s := New(db)
			s.SetConfig(&config.Config{Service: config.ServiceConfig{CleanUsageHistory: true, UsageHistoryRetentionDays: test.days}})
			for _, tick := range []time.Time{monday.Add(-time.Minute), monday.Add(31 * time.Minute)} {
				if err := s.Tick(tick); err != nil {
					t.Fatal(err)
				}
			}
			var remaining []database.NodesUserUsageHistory
			if err := db.Order("created_at DESC").Find(&remaining).Error; err != nil {
				t.Fatal(err)
			}
			if len(remaining) != test.want || !remaining[0].CreatedAt.Equal(monday) {
				t.Fatalf("unexpected retained usage: %+v", remaining)
			}
		})
	}
}

func addUser(t *testing.T, db *gorm.DB, name, status, strategy string, expire time.Time, limit, used uint64) uint64 {
	t.Helper()
	user := database.User{ShortUUID: uuid.NewString()[:16], Username: name, Status: status, TrafficLimitStrategy: strategy,
		TrafficLimitBytes: limit, ExpireAt: expire, VlessUUID: uuid.NewString(), CreatedAt: time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.UserTraffic{ID: user.ID, UsedTrafficBytes: used}).Error; err != nil {
		t.Fatal(err)
	}
	return user.ID
}

func used(t *testing.T, db *gorm.DB, id uint64) uint64 {
	var traffic database.UserTraffic
	db.First(&traffic, id)
	return traffic.UsedTrafficBytes
}

func TestCalendarResetsAreBaselinedCaughtUpAndIdempotent(t *testing.T) {
	db := testDB(t)
	future := time.Now().Add(365 * 24 * time.Hour)
	weekly := addUser(t, db, "weekly", "ACTIVE", "WEEK", future, 0, 500)
	s := New(db)

	// Wednesday: first sight of the task records a baseline, no reset.
	wednesday := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	if err := s.Tick(wednesday); err != nil {
		t.Fatal(err)
	}
	if used(t, db, weekly) != 500 {
		t.Fatal("first tick must not reset retroactively")
	}
	// The process was down over Monday 9 March; the next tick catches up once.
	thursday := time.Date(2026, 3, 12, 9, 0, 0, 0, time.UTC)
	if err := s.Tick(thursday); err != nil {
		t.Fatal(err)
	}
	if used(t, db, weekly) != 0 {
		t.Fatal("missed weekly reset was not caught up")
	}
	db.Model(&database.UserTraffic{}).Where("id = ?", weekly).Update("used_traffic_bytes", 42)
	if err := s.Tick(thursday.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if used(t, db, weekly) != 42 {
		t.Fatal("weekly reset ran twice for the same Monday")
	}
}

func TestRollingResetReplaysEveryMissedDay(t *testing.T) {
	db := testDB(t)
	future := time.Now().Add(365 * 24 * time.Hour)
	rolling := addUser(t, db, "rolling", "ACTIVE", "MONTH_ROLLING", future, 0, 900) // created on the 15th
	s := New(db)
	if err := s.Tick(time.Date(2026, 3, 13, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	// Down on the 14th-16th; the 15th must still be processed.
	if err := s.Tick(time.Date(2026, 3, 17, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if used(t, db, rolling) != 0 {
		t.Fatal("rolling reset for a missed creation day was skipped")
	}
}

func TestRollingResetIncludesLaterCreationDaysOnShortMonth(t *testing.T) {
	db := testDB(t)
	future := time.Now().Add(365 * 24 * time.Hour)
	jan31 := addUser(t, db, "jan31", "ACTIVE", "MONTH_ROLLING", future, 0, 900)
	feb28 := addUser(t, db, "feb28", "ACTIVE", "MONTH_ROLLING", future, 0, 900)
	for id, createdAt := range map[uint64]time.Time{
		jan31: time.Date(2026, time.January, 31, 9, 0, 0, 0, time.UTC),
		feb28: time.Date(2026, time.February, 28, 0, 0, 0, 0, time.UTC),
	} {
		if err := db.Model(&database.User{}).Where("id = ?", id).Update("created_at", createdAt).Error; err != nil {
			t.Fatal(err)
		}
	}
	s := New(db)
	for _, day := range []int{27, 28} {
		if err := s.Tick(time.Date(2026, time.February, day, 12, 0, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	if got := used(t, db, jan31); got != 0 {
		t.Fatalf("January 31 user kept %d bytes after February reset", got)
	}
	if got := used(t, db, feb28); got != 900 {
		t.Fatalf("user created this month kept %d bytes, want 900", got)
	}
}

func TestReviewUsersExpiresLimitsAndNotifies(t *testing.T) {
	db := testDB(t)
	notifier, err := notify.New(&config.Config{Notifications: config.NotificationsConfig{WebhookEnabled: true, WebhookURLs: []string{"https://h.example.com"}, WebhookSecretHeader: strings.Repeat("s", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	notify.SetDefault(notifier)
	t.Cleanup(func() { notify.SetDefault(nil) })

	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	past, future := now.Add(-time.Hour), now.Add(48*time.Hour)
	expiredActive := addUser(t, db, "expired_active", "ACTIVE", "NO_RESET", past, 0, 0)
	expiredLimited := addUser(t, db, "expired_limited", "LIMITED", "NO_RESET", past, 0, 0)
	overLimit := addUser(t, db, "over_limit", "ACTIVE", "NO_RESET", future, 100, 150)
	disabled := addUser(t, db, "disabled", "DISABLED", "NO_RESET", past, 0, 0)
	threshold := addUser(t, db, "threshold", "ACTIVE", "NO_RESET", future, 100, 85)

	s := New(db)
	s.SetConfig(&config.Config{Notifications: config.NotificationsConfig{BandwidthUsageThresholds: []int{50, 80}}})
	for i := 0; i < 2; i++ {
		if err := s.Tick(now); err != nil {
			t.Fatal(err)
		}
	}
	status := func(id uint64) string {
		var user database.User
		db.First(&user, id)
		return user.Status
	}
	if status(expiredActive) != "EXPIRED" || status(expiredLimited) != "EXPIRED" || status(overLimit) != "LIMITED" || status(disabled) != "DISABLED" {
		t.Fatalf("statuses: %s %s %s %s", status(expiredActive), status(expiredLimited), status(overLimit), status(disabled))
	}
	var user database.User
	db.First(&user, threshold)
	if user.LastTriggeredThreshold != 80 {
		t.Fatalf("threshold = %d, want 80", user.LastTriggeredThreshold)
	}
	var events []database.Job
	db.Where("kind = 'webhook'").Find(&events)
	count := map[string]int{}
	for _, job := range events {
		count[job.EntityID]++
	}
	if count["user.expired"] != 2 || count["user.limited"] != 1 || count["user.bandwidth_usage_threshold_reached"] != 1 {
		t.Fatalf("unexpected events %v", count)
	}
}

func TestThresholdNotificationsRunOnTheirOwnInterval(t *testing.T) {
	db := testDB(t)
	now := time.Date(2026, 3, 4, 12, 0, 0, 0, time.UTC)
	id := addUser(t, db, "threshold_schedule", "ACTIVE", "NO_RESET", now.Add(24*time.Hour), 100, 50)
	s := New(db)
	s.SetConfig(&config.Config{Notifications: config.NotificationsConfig{BandwidthUsageThresholds: []int{80, 50, 50}}})
	assertThreshold := func(at time.Time, want int) {
		t.Helper()
		if err := s.Tick(at); err != nil {
			t.Fatal(err)
		}
		var user database.User
		if err := db.First(&user, id).Error; err != nil {
			t.Fatal(err)
		}
		if user.LastTriggeredThreshold != want {
			t.Fatalf("threshold at %s = %d, want %d", at, user.LastTriggeredThreshold, want)
		}
	}
	assertThreshold(now, 50)
	if err := db.Model(&database.UserTraffic{}).Where("id = ?", id).Update("used_traffic_bytes", 80).Error; err != nil {
		t.Fatal(err)
	}
	assertThreshold(now.Add(15*time.Second), 50)
	assertThreshold(now.Add(5*time.Minute), 80)
}

func TestThresholdNotificationsContinuePastFirstBatch(t *testing.T) {
	db := testDB(t)
	now := time.Now().UTC().Truncate(5 * time.Minute)
	users := make([]database.User, 5001)
	for i := range users {
		name := fmt.Sprintf("threshold_%05d", i)
		users[i] = database.User{Username: name, ShortUUID: name, Status: "ACTIVE", ExpireAt: now.Add(time.Hour), TrafficLimitBytes: 100}
	}
	if err := db.CreateInBatches(users, 100).Error; err != nil {
		t.Fatal(err)
	}
	traffic := make([]database.UserTraffic, len(users))
	for i, user := range users {
		traffic[i] = database.UserTraffic{ID: user.ID, UsedTrafficBytes: 80}
	}
	if err := db.CreateInBatches(traffic, 100).Error; err != nil {
		t.Fatal(err)
	}
	s := New(db)
	s.SetConfig(&config.Config{Notifications: config.NotificationsConfig{BandwidthUsageThresholds: []int{80}}})
	if err := s.Tick(now); err != nil {
		t.Fatal(err)
	}
	var crossed int64
	if err := db.Model(&database.User{}).Where("last_triggered_threshold = ?", 80).Count(&crossed).Error; err != nil {
		t.Fatal(err)
	}
	if crossed != int64(len(users)) {
		t.Fatalf("updated %d users, want %d", crossed, len(users))
	}
}

func TestBatchedResetResumesAfterPartialFailureWithoutDoubleReset(t *testing.T) {
	db := testDB(t)
	total := 600
	if db.Dialector.Name() == "postgres" {
		total = 5200 // Cross the 5000-row PostgreSQL batch boundary.
	}
	future := time.Now().UTC().Add(365 * 24 * time.Hour)
	list := make([]database.User, total)
	for i := range total {
		name := fmt.Sprintf("daily_%05d", i+1)
		list[i] = database.User{
			Username:             name,
			ShortUUID:            name,
			Status:               "ACTIVE",
			TrafficLimitStrategy: "DAY",
			ExpireAt:             future,
			VlessUUID:            uuid.NewString(),
		}
	}
	if err := db.CreateInBatches(list, 200).Error; err != nil {
		t.Fatal(err)
	}
	traffic := make([]database.UserTraffic, total)
	for i := range total {
		traffic[i] = database.UserTraffic{ID: list[i].ID, UsedTrafficBytes: 500, LifetimeUsedTrafficBytes: 500}
	}
	if err := db.CreateInBatches(traffic, 200).Error; err != nil {
		t.Fatal(err)
	}

	s := New(db)
	day1 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	if err := s.Tick(day1); err != nil {
		t.Fatal(err)
	}

	// Fail the second batch of day 2's reset so batch 1 commits and cursor stays on day 1.
	var userUpdates atomic.Int32
	var failSecond atomic.Bool
	failSecond.Store(true)
	cbName := "test:fail_second_reset_batch"
	if err := db.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if failSecond.Load() && tx.Statement.Table == "users" {
			if userUpdates.Add(1) == 2 {
				_ = tx.AddError(errors.New("simulated mid-reset failure"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(cbName) })

	day2 := time.Date(2026, 4, 2, 12, 0, 0, 0, time.UTC)
	if err := s.Tick(day2); err == nil {
		t.Fatal("expected mid-reset error on first attempt")
	}

	// Cursor must not have advanced yet.
	var cursor database.ScheduledExecution
	if err := db.First(&cursor, "id = ?", "cursor/reset/DAY").Error; err != nil {
		t.Fatal(err)
	}
	wantInstant := time.Date(2026, 4, 2, 0, 5, 0, 0, time.UTC)
	if !cursor.ExecutedAt.UTC().Before(wantInstant) {
		t.Fatalf("cursor advanced despite failure: %s", cursor.ExecutedAt)
	}

	// Batch 1 user already reset -> simulate fresh traffic before retry.
	firstID := list[0].ID
	lastID := list[total-1].ID
	if used(t, db, firstID) != 0 {
		t.Fatalf("first batch user was not committed: used=%d", used(t, db, firstID))
	}
	if used(t, db, lastID) != 500 {
		t.Fatalf("second batch user should still be unreset: used=%d", used(t, db, lastID))
	}
	if err := db.Model(&database.UserTraffic{}).Where("id = ?", firstID).Update("used_traffic_bytes", 77).Error; err != nil {
		t.Fatal(err)
	}

	// Resume without error: batch 1 traffic (77) MUST be preserved, batch 2 reset to 0.
	failSecond.Store(false)
	if err := s.Tick(day2.Add(time.Minute)); err != nil {
		t.Fatalf("resume tick failed: %v", err)
	}
	if got := used(t, db, firstID); got != 77 {
		t.Fatalf("batch 1 user was double-reset: used=%d want 77", got)
	}
	if got := used(t, db, lastID); got != 0 {
		t.Fatalf("batch 2 user was not reset on resume: used=%d want 0", got)
	}
	if err := db.First(&cursor, "id = ?", "cursor/reset/DAY").Error; err != nil {
		t.Fatal(err)
	}
	if !cursor.ExecutedAt.UTC().Equal(wantInstant) {
		t.Fatalf("cursor=%s want %s", cursor.ExecutedAt, wantInstant)
	}
}

func TestThresholdNotificationsRunBeforeScheduledReset(t *testing.T) {
	db := testDB(t)
	notifier, err := notify.New(&config.Config{Notifications: config.NotificationsConfig{WebhookEnabled: true, WebhookURLs: []string{"https://h.example.com"}, WebhookSecretHeader: strings.Repeat("s", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	notify.SetDefault(notifier)
	t.Cleanup(func() { notify.SetDefault(nil) })

	s := New(db)
	s.SetConfig(&config.Config{Notifications: config.NotificationsConfig{BandwidthUsageThresholds: []int{80}}})
	beforeReset := time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)
	if err := s.Tick(beforeReset); err != nil {
		t.Fatal(err)
	}
	id := addUser(t, db, "day_threshold", "ACTIVE", "DAY", beforeReset.Add(48*time.Hour), 100, 85)
	atReset := time.Date(2026, 3, 4, 0, 5, 0, 0, time.UTC)
	if err := s.Tick(atReset); err != nil {
		t.Fatal(err)
	}
	if got := used(t, db, id); got != 0 {
		t.Fatalf("traffic was not reset at 00:05: %d", got)
	}
	var events int64
	if err := db.Model(&database.Job{}).Where("kind = ? AND entity_id = ?", "webhook", "user.bandwidth_usage_threshold_reached").Count(&events).Error; err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Fatalf("threshold events = %d, want 1 before daily reset", events)
	}
}

func TestNodeTrafficThresholdRearmsAndBillingWindows(t *testing.T) {
	db := testDB(t)
	notifier, err := notify.New(&config.Config{Notifications: config.NotificationsConfig{WebhookEnabled: true, WebhookURLs: []string{"https://example.org"}, WebhookSecretHeader: strings.Repeat("s", 32)}})
	if err != nil {
		t.Fatal(err)
	}
	notify.SetDefault(notifier)
	t.Cleanup(func() { notify.SetDefault(nil) })
	s := New(db)
	n := database.Node{UUID: "edge", Name: "edge", Address: "edge.test", IsTrafficTrackingActive: true, TrafficLimitBytes: 100, NotifyPercent: 80}
	if err := db.Create(&n).Error; err != nil {
		t.Fatal(err)
	}
	for _, used := range []int{79, 80, 81, 1, 80} {
		if err := db.Model(&n).Update("traffic_used_bytes", used).Error; err != nil {
			t.Fatal(err)
		}
		if err := s.reviewNodes(); err != nil {
			t.Fatal(err)
		}
	}
	day := time.Date(2026, 1, 31, 0, 0, 0, 0, time.UTC)
	if err := db.Create(&database.InfraProvider{UUID: "provider", Name: "provider"}).Error; err != nil {
		t.Fatal(err)
	}
	for i, due := range []time.Time{day.Add(-time.Second), day, day.AddDate(0, 0, 7), day.AddDate(0, 0, 8)} {
		if err := db.Create(&database.InfraBillingNode{UUID: due.Format("20060102"), ProviderUUID: "provider", Name: fmt.Sprint(i), NextBillingAt: due}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := s.billingNotifications(db, day.Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var events []database.Job
	if err := db.Where("kind = ?", "webhook").Find(&events).Error; err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, event := range events {
		counts[event.EntityID]++
	}
	if len(events) != 5 || counts["node.traffic_notify"] != 2 || counts["crm.infra_billing_node_payment_overdue_24hrs"] != 1 || counts["crm.infra_billing_node_payment_due_today"] != 1 || counts["crm.infra_billing_node_payment_in_7_days"] != 1 {
		t.Fatalf("events: %v", counts)
	}
}
