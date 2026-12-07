package users

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/jobs"
	"gowave/internal/testdb"
)

func seedBulkUsers(t *testing.T, db *gorm.DB, prefix string, count int, status, strategy string, expireAt time.Time, usedBytes uint64) []database.User {
	t.Helper()
	list := make([]database.User, count)
	for i := range count {
		name := fmt.Sprintf("%s_%05d", prefix, i+1)
		list[i] = database.User{
			ShortUUID:            name,
			Username:             name,
			Status:               status,
			TrafficLimitStrategy: strategy,
			ExpireAt:             expireAt,
			VlessUUID:            fmt.Sprintf("00000000-0000-4000-8000-%012x", uint64(i+1)+uint64(prefix[0])*1000000),
		}
	}
	if err := db.CreateInBatches(list, 200).Error; err != nil {
		t.Fatal(err)
	}
	traffic := make([]database.UserTraffic, count)
	for i := range count {
		traffic[i] = database.UserTraffic{ID: list[i].ID, UsedTrafficBytes: usedBytes, LifetimeUsedTrafficBytes: usedBytes}
	}
	if err := db.CreateInBatches(traffic, 200).Error; err != nil {
		t.Fatal(err)
	}
	return list
}

func TestAsyncBulkAllExtendExpirationResumesWithoutDoubleApplying(t *testing.T) {
	db := testdb.Open(t)
	baseExpiry := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	seedBulkUsers(t, db, "ext", 10, "ACTIVE", "NO_RESET", baseExpiry, 0)

	svc := NewService(db)
	svc.batchSize = 3
	q := jobs.New(db)
	svc.RegisterBulkJobs(q)
	q.Register(jobs.UserSyncBulk, func(context.Context, *database.Job) error { return nil })
	h := NewHandler(svc, "sub.example.test")
	h.EnableAsyncBulk()

	req := httptest.NewRequest(http.MethodPost, "/api/users/bulk/all/extend-expiration-date", bytes.NewReader([]byte(`{"extendDays":7}`)))
	w := httptest.NewRecorder()
	h.BulkAllExtendExpirationDate(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}

	// Async handler must not have modified rows before the worker runs.
	var untouched int64
	db.Model(&database.User{}).Where("expire_at = ?", baseExpiry).Count(&untouched)
	if untouched != 10 {
		t.Fatalf("expected 10 untouched users before worker run, got %d", untouched)
	}

	// Simulate crash on batch 3 (after batches 1 and 2 = 6 users committed).
	var batchUpdates atomic.Int32
	injectFail := atomic.Bool{}
	injectFail.Store(true)
	cbName := "test:fail_third_bulk_batch"
	if err := db.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if injectFail.Load() && tx.Statement.Table == "users" {
			if batchUpdates.Add(1) == 3 {
				_ = tx.AddError(errors.New("simulated crash"))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(cbName) })

	worked, err := q.RunOne(context.Background())
	if !worked || err == nil {
		t.Fatalf("expected simulated failure on attempt 1: worked=%v err=%v", worked, err)
	}

	wantExpiry := baseExpiry.AddDate(0, 0, 7)
	var afterFirst int64
	db.Model(&database.User{}).Where("expire_at = ?", wantExpiry).Count(&afterFirst)
	if afterFirst != 6 {
		t.Fatalf("expected 6 extended users after crash on batch 3, got %d", afterFirst)
	}

	// Make the job immediately runnable and resume without failure.
	injectFail.Store(false)
	if err := db.Model(&database.Job{}).Where("kind = ?", BulkJobKind).Update("available_at", time.Now().UTC().Add(-time.Second)).Error; err != nil {
		t.Fatal(err)
	}
	worked, err = q.RunOne(context.Background())
	if !worked || err != nil {
		t.Fatalf("resume failed: worked=%v err=%v", worked, err)
	}

	var all []database.User
	if err := db.Order("id ASC").Find(&all).Error; err != nil {
		t.Fatal(err)
	}
	for _, u := range all {
		if !u.ExpireAt.UTC().Equal(wantExpiry) {
			t.Fatalf("user %d expire_at=%s, want %s (possible double extension)", u.ID, u.ExpireAt.UTC(), wantExpiry)
		}
	}
	var job database.Job
	if err := db.First(&job, "kind = ?", BulkJobKind).Error; err != nil {
		t.Fatal(err)
	}
	if job.State != "completed" {
		t.Fatalf("job state=%s last_error=%q", job.State, job.LastError)
	}
}

func TestAsyncBulkAllResetUpdateAndDeleteByStatus(t *testing.T) {
	db := testdb.Open(t)
	if err := db.Create(&database.Node{UUID: "node-1", Name: "node-1", Address: "127.0.0.1", IsDisabled: false}).Error; err != nil {
		t.Fatal(err)
	}
	future := time.Now().UTC().Add(30 * 24 * time.Hour)
	seedBulkUsers(t, db, "lim", 7, "LIMITED", "MONTH", future, 999)
	seedBulkUsers(t, db, "exp", 4, "EXPIRED", "NO_RESET", future.Add(-60*24*time.Hour), 500)

	svc := NewService(db)
	svc.batchSize = 3
	q := jobs.New(db)
	svc.RegisterBulkJobs(q)
	q.Register(jobs.UserSyncBulk, func(context.Context, *database.Job) error { return nil })
	h := NewHandler(svc, "sub.example.test")
	h.EnableAsyncBulk()

	// Invalid inputs must be rejected synchronously with 400 and enqueue no job.
	for _, tc := range []struct {
		name string
		call func(http.ResponseWriter, *http.Request)
		path string
		body string
	}{
		{"invalid days", h.BulkAllExtendExpirationDate, "/api/users/bulk/all/extend-expiration-date", `{"extendDays":0}`},
		{"invalid update status", h.BulkAllUpdate, "/api/users/bulk/all/update", `{"status":"BOGUS"}`},
		{"invalid delete status", h.BulkDeleteByStatus, "/api/users/bulk/delete-by-status", `{"status":"BOGUS"}`},
	} {
		w := httptest.NewRecorder()
		tc.call(w, httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader([]byte(tc.body))))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d want 400", tc.name, w.Code)
		}
	}
	var queued int64
	db.Model(&database.Job{}).Where("kind = ?", BulkJobKind).Count(&queued)
	if queued != 0 {
		t.Fatalf("invalid inputs enqueued %d jobs", queued)
	}

	drain := func() {
		t.Helper()
		for {
			var pending int64
			db.Model(&database.Job{}).Where("kind = ? AND state = 'pending'", BulkJobKind).Count(&pending)
			if pending == 0 {
				return
			}
			worked, err := q.RunOne(context.Background())
			if err != nil {
				t.Fatalf("bulk job error: %v", err)
			}
			if !worked {
				t.Fatal("pending bulk job was not claimed")
			}
		}
	}

	// 1. Reset traffic across all 11 users -> 7 LIMITED reactivated to ACTIVE.
	w := httptest.NewRecorder()
	h.BulkAllResetTraffic(w, httptest.NewRequest(http.MethodPost, "/api/users/bulk/all/reset-traffic", nil))
	if w.Code != http.StatusAccepted {
		t.Fatalf("reset status=%d", w.Code)
	}
	drain()
	var nonZero int64
	db.Model(&database.UserTraffic{}).Where("used_traffic_bytes <> 0").Count(&nonZero)
	if nonZero != 0 {
		t.Fatalf("%d users retained traffic after reset", nonZero)
	}
	var activeCount int64
	db.Model(&database.User{}).Where("status = 'ACTIVE'").Count(&activeCount)
	if activeCount != 7 {
		t.Fatalf("activeCount=%d want 7", activeCount)
	}

	// 2. Bulk all update description.
	w = httptest.NewRecorder()
	h.BulkAllUpdate(w, httptest.NewRequest(http.MethodPost, "/api/users/bulk/all/update", bytes.NewReader([]byte(`{"description":"updated-all"}`))))
	if w.Code != http.StatusAccepted {
		t.Fatalf("update status=%d", w.Code)
	}
	drain()
	var descCount int64
	db.Model(&database.User{}).Where("description = ?", "updated-all").Count(&descCount)
	if descCount != 11 {
		t.Fatalf("descCount=%d want 11", descCount)
	}

	// 3. Delete 4 EXPIRED users in batches with tombstone node-sync payloads.
	w = httptest.NewRecorder()
	h.BulkDeleteByStatus(w, httptest.NewRequest(http.MethodPost, "/api/users/bulk/delete-by-status", bytes.NewReader([]byte(`{"status":"EXPIRED"}`))))
	if w.Code != http.StatusAccepted {
		t.Fatalf("delete-by-status status=%d", w.Code)
	}
	drain()
	var left int64
	db.Model(&database.User{}).Count(&left)
	if left != 7 {
		t.Fatalf("left=%d want 7", left)
	}
	var syncJobs []database.Job
	db.Where("kind = ?", jobs.UserSyncBulk).Find(&syncJobs)
	deletedSyncs := 0
	for _, j := range syncJobs {
		var entries []jobs.UserSync
		if err := json.Unmarshal([]byte(j.Payload), &entries); err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Deleted && e.VlessUUID != "" {
				deletedSyncs++
			}
		}
	}
	if deletedSyncs != 4 {
		t.Fatalf("deletedSyncs=%d want 4", deletedSyncs)
	}
}

func TestBulkAllLeaseLossRollsBackBatch(t *testing.T) {
	db := testdb.Open(t)
	baseExpiry := time.Date(2030, 5, 1, 0, 0, 0, 0, time.UTC)
	seedBulkUsers(t, db, "lease", 4, "ACTIVE", "NO_RESET", baseExpiry, 0)

	svc := NewService(db)
	svc.batchSize = 2
	q := jobs.New(db)
	svc.RegisterBulkJobs(q)
	if err := svc.EnqueueBulkAllExtendExpirationDate(5); err != nil {
		t.Fatal(err)
	}

	// Steal the job lease on a separate hook just as Checkpoint updates jobs.
	cbName := "test:steal_bulk_lease"
	var stolen atomic.Bool
	if err := db.Callback().Update().Before("gorm:update").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table == "jobs" && !stolen.Load() {
			// Match Checkpoint's updates map containing "result" and "lease_until".
			if m, ok := tx.Statement.Dest.(map[string]interface{}); ok {
				if _, hasResult := m["result"]; hasResult {
					stolen.Store(true)
					tx.Where("1 = 0")
				}
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Update().Remove(cbName) })

	worked, err := q.RunOne(context.Background())
	if !worked || !errors.Is(err, jobs.ErrLeaseLost) {
		t.Fatalf("worked=%v err=%v want ErrLeaseLost", worked, err)
	}
	var untouched int64
	db.Model(&database.User{}).Where("expire_at = ?", baseExpiry).Count(&untouched)
	if untouched != 4 {
		t.Fatalf("rolled-back batch leaked updates: untouched=%d want 4", untouched)
	}
}

func TestPostgresConcurrentBotUpdateDuringBatchedReset(t *testing.T) {
	db := testdb.Open(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("requires PostgreSQL")
	}
	future := time.Now().UTC().Add(30 * 24 * time.Hour)
	past := time.Now().UTC().Add(-48 * time.Hour)
	if err := db.Exec(`INSERT INTO users (short_uuid, username, status, traffic_limit_strategy, expire_at, last_traffic_reset_at, vless_uuid, created_at, updated_at)
		SELECT 's_' || g, 'u_' || g, 'ACTIVE', 'MONTH', ?, ?, gen_random_uuid()::text, ?, ?
		FROM generate_series(1, 15000) g`, future, past, past, past).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO user_traffic (id, used_traffic_bytes, lifetime_used_traffic_bytes)
		SELECT id, 12345, 12345 FROM users`).Error; err != nil {
		t.Fatal(err)
	}

	svc := NewService(db)
	done := make(chan error, 1)
	var maxBotLatency time.Duration
	var botOps int
	var mu sync.Mutex
	stopBot := make(chan struct{})
	botDone := make(chan struct{})
	go func() {
		defer close(botDone)
		for i := 0; ; i++ {
			select {
			case <-stopBot:
				return
			default:
			}
			uid := uint64((i % 20) + 1)
			t0 := time.Now()
			err := db.Model(&database.User{}).Where("id = ?", uid).Update("description", fmt.Sprintf("bot-%d", i)).Error
			dt := time.Since(t0)
			if err != nil {
				t.Errorf("concurrent bot update failed: %v", err)
				return
			}
			mu.Lock()
			botOps++
			if dt > maxBotLatency {
				maxBotLatency = dt
			}
			mu.Unlock()
		}
	}()

	resetStart := time.Now()
	done <- svc.ResetTrafficByStrategy("MONTH", time.Now().UTC())
	resetDur := time.Since(resetStart)
	close(stopBot)
	<-botDone

	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var remaining int64
	db.Model(&database.UserTraffic{}).Where("used_traffic_bytes <> 0").Count(&remaining)
	if remaining != 0 {
		t.Fatalf("%d users were not reset", remaining)
	}
	if botOps == 0 {
		t.Fatal("expected concurrent bot updates to execute during reset")
	}
	t.Logf("15k reset=%s botOps=%d maxBotLatency=%s", resetDur.Round(time.Millisecond), botOps, maxBotLatency.Round(time.Millisecond))
}

func TestApplyBulkJobPreservesNewerResetMarkerAndChecksCurrentExpiry(t *testing.T) {
	db := testdb.Open(t)
	svc := NewService(db)
	now := time.Now().UTC().Truncate(time.Second)
	scheduled := now.Add(-10 * time.Second)
	olderEnqueue := now.Add(-30 * time.Second)

	active := database.User{
		ShortUUID:          "keep-marker",
		Username:           "keep-marker",
		Status:             "ACTIVE",
		ExpireAt:           now.Add(time.Hour),
		LastTrafficResetAt: &scheduled,
	}
	expiredLimited := database.User{
		ShortUUID: "exp-limited",
		Username:  "exp-limited",
		Status:    "LIMITED",
		ExpireAt:  now.Add(-5 * time.Second), // future relative to olderEnqueue, expired now
	}
	stillExpired := database.User{
		ShortUUID: "still-exp",
		Username:  "still-exp",
		Status:    "EXPIRED",
		ExpireAt:  now.Add(-24*time.Hour - 5*time.Second), // +1 day is past now, after olderEnqueue
	}
	for _, u := range []*database.User{&active, &expiredLimited, &stillExpired} {
		if err := db.Create(u).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&database.UserTraffic{ID: u.ID, UsedTrafficBytes: 500}).Error; err != nil {
			t.Fatal(err)
		}
	}

	q := jobs.New(db)
	q.RegisterLongRunning(BulkJobKind, time.Minute, false, svc.ApplyBulkJob)

	if err := jobs.Enqueue(db, BulkJobKind, "reset-traffic", bulkJobTarget, jobs.NextRevision(), bulkJobPayload{
		Op:  "reset-traffic",
		Now: olderEnqueue,
	}); err != nil {
		t.Fatal(err)
	}
	if worked, err := q.RunOne(context.Background()); !worked || err != nil {
		t.Fatalf("reset job: worked=%v err=%v", worked, err)
	}

	var gotActive, gotLimited database.User
	db.Preload("Traffic").First(&gotActive, active.ID)
	if gotActive.Traffic.UsedTrafficBytes != 0 {
		t.Fatalf("active traffic not cleared: %d", gotActive.Traffic.UsedTrafficBytes)
	}
	if gotActive.LastTrafficResetAt == nil || gotActive.LastTrafficResetAt.UTC().Before(scheduled) {
		t.Fatalf("last_traffic_reset_at moved backward: got=%v want>=%s", gotActive.LastTrafficResetAt, scheduled)
	}
	db.First(&gotLimited, expiredLimited.ID)
	if gotLimited.Status != "EXPIRED" {
		t.Fatalf("expired LIMITED user status = %s, want EXPIRED", gotLimited.Status)
	}

	if err := jobs.Enqueue(db, BulkJobKind, "extend-expiration-date", bulkJobTarget, jobs.NextRevision(), bulkJobPayload{
		Op:   "extend-expiration-date",
		Days: 1,
		Now:  olderEnqueue,
	}); err != nil {
		t.Fatal(err)
	}
	if worked, err := q.RunOne(context.Background()); !worked || err != nil {
		t.Fatalf("extend job: worked=%v err=%v", worked, err)
	}
	var gotExpired database.User
	db.First(&gotExpired, stillExpired.ID)
	if gotExpired.Status != "EXPIRED" {
		t.Fatalf("still-expired user reactivated: status=%s, want EXPIRED", gotExpired.Status)
	}
}
