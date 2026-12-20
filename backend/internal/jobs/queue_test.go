package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/testdb"
	"sync"
	"testing"
	"time"
)

func TestQueueRollbackRetryAndLease(t *testing.T) {
	db, err := database.Init("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if err := database.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback")
	db.Transaction(func(tx *gorm.DB) error {
		if err := Enqueue(tx, "test", "user", "node", 1, nil); err != nil {
			return err
		}
		return rollback
	})
	var count int64
	db.Model(&database.Job{}).Count(&count)
	if count != 0 {
		t.Fatal("job escaped rolled back transaction")
	}
	Enqueue(db, "test", "user", "node", 1, nil)
	Enqueue(db, "test", "user", "node", 1, nil)
	db.Model(&database.Job{}).Count(&count)
	if count != 1 {
		t.Fatal("duplicate job")
	}
	q := New(db)
	q.Register("test", func(context.Context, *database.Job) error { return errors.New("offline") })
	worked, err := q.RunOne(context.Background())
	if !worked || err == nil {
		t.Fatal("failed job not attempted")
	}
	var job database.Job
	db.First(&job)
	if job.State != "pending" || job.Attempts != 1 || job.LastError == "" || job.LeaseUntil != nil {
		t.Fatalf("retry state %+v", job)
	}
	if worked, _ := q.RunOne(context.Background()); worked {
		t.Fatal("retry ignored backoff")
	}
	db.Model(&job).Updates(map[string]interface{}{"state": "running", "lease_until": time.Now().UTC().Add(-time.Minute), "available_at": time.Now().UTC().Add(-time.Minute)})
	q.Register("test", func(context.Context, *database.Job) error { return nil })
	if worked, err := q.RunOne(context.Background()); !worked || err != nil {
		t.Fatalf("lost lease not recovered %v", err)
	}
	db.First(&job)
	if job.State != "completed" || job.Attempts != 2 {
		t.Fatalf("not completed %+v", job)
	}
}

func TestDisjointUserBatchesKeepExclusiveNodeOperationsBlocked(t *testing.T) {
	db := testdb.Open(t)
	const node = "same-node"
	if err := db.Create(&database.Node{UUID: node, Name: node, Address: "example.com"}).Error; err != nil {
		t.Fatal(err)
	}
	for _, users := range [][]UserSync{
		{{ID: 20}, {ID: 10}, {ID: 15}},
		{{ID: 20}, {ID: 25}},
		{{ID: 90}, {ID: 80}},
	} {
		if err := EnqueueUserBatch(db, users); err != nil {
			t.Fatal(err)
		}
	}
	if err := EnqueueNode(db, node, "node-start"); err != nil {
		t.Fatal(err)
	}
	// A persisted bulk job created before the migration has no range.
	if err := Enqueue(db, UserSyncBulk, "old", node, 1, []UserSync{{ID: 40}}); err != nil {
		t.Fatal(err)
	}
	queue := New(db)
	claim := func(entity string) *database.Job {
		t.Helper()
		job, err := queue.claim()
		if err != nil || job.EntityID != entity {
			t.Fatalf("claim for %q got %+v, %v", entity, job, err)
		}
		return job
	}
	finish := func(job *database.Job) {
		t.Helper()
		if err := db.Model(job).Update("state", "completed").Error; err != nil {
			t.Fatal(err)
		}
	}
	blocked := func() {
		t.Helper()
		if _, err := queue.claim(); !errors.Is(err, gorm.ErrRecordNotFound) {
			t.Fatalf("conflicting job was available: %v", err)
		}
	}
	first := claim("10-20")
	disjoint := claim("80-90")
	blocked()
	finish(first)
	overlap := claim("20-25")
	blocked()
	finish(disjoint)
	finish(overlap)
	start := claim(node)
	blocked()
	finish(start)
	claim("old")
}

func TestEnqueueKeepsNodePayloadsWithinRPCBatchLimit(t *testing.T) {
	db := testdb.Open(t)
	node := database.Node{UUID: "batch-target", Name: "batch-target", Address: "example.com"}
	if err := db.Create(&node).Error; err != nil {
		t.Fatal(err)
	}
	users := make([]UserSync, MaxUserSyncBatch+1)
	for i := range users {
		users[i].ID = uint64(i + 1)
	}
	if err := EnqueueUserBatch(db, users); err != nil {
		t.Fatal(err)
	}
	var jobs []database.Job
	if err := db.Order("user_id_from").Find(&jobs).Error; err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs = %d, want 2", len(jobs))
	}
	for i, want := range []int{MaxUserSyncBatch, 1} {
		var payload []UserSync
		job := jobs[i]
		if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil || len(payload) != want || job.UserIDFrom == nil || job.UserIDThrough == nil ||
			*job.UserIDFrom != payload[0].ID || *job.UserIDThrough != payload[want-1].ID {
			t.Fatalf("unexpected job %d range or size (%d users): %v", i, len(payload), err)
		}
	}
}
func TestPerNodeSerialization(t *testing.T) {
	db, err := database.Init("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	defer sql.Close()
	database.AutoMigrate(db)
	Enqueue(db, "test", "one", "node", 1, nil)
	Enqueue(db, "test", "two", "node", 1, nil)
	Enqueue(db, "test", "other", "other-node", 1, nil)
	q := New(db)
	first, err := q.claim()
	if err != nil {
		t.Fatal(err)
	}
	second, err := q.claim()
	if err != nil {
		t.Fatal(err)
	}
	if first.Target == second.Target {
		t.Fatal("leased two jobs for same node")
	}
	if _, err := q.claim(); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatal("same-node job acquired during active lease", err)
	}
}

func TestPermanentErrorFailsWithoutRetry(t *testing.T) {
	db, err := database.Init("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if err := database.AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	Enqueue(db, "test", "node", "node", 1, nil)
	q := New(db)
	q.Register("test", func(context.Context, *database.Job) error { return Permanent(errors.New("no binary")) })
	if worked, err := q.RunOne(context.Background()); !worked || err == nil {
		t.Fatal("failed job not attempted")
	}
	var job database.Job
	db.First(&job)
	if job.State != "failed" || job.Attempts != 1 || job.LastError != "no binary" {
		t.Fatalf("permanent failure state %+v", job)
	}
}

func TestNextRevisionIsStrictlyUniqueUnderConcurrency(t *testing.T) {
	const workers = 8
	const perWorker = 500
	results := make([][]uint64, workers)
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			out := make([]uint64, perWorker)
			for i := range perWorker {
				out[i] = NextRevision()
				if i > 0 && out[i] <= out[i-1] {
					t.Errorf("non-monotonic revision: %d <= %d", out[i], out[i-1])
				}
			}
			results[idx] = out
		}(w)
	}
	wg.Wait()
	seen := make(map[uint64]struct{}, workers*perWorker)
	for _, batch := range results {
		for _, v := range batch {
			if _, dup := seen[v]; dup {
				t.Fatalf("duplicate revision %d", v)
			}
			seen[v] = struct{}{}
		}
	}
}

func TestLongRunningJobHeartbeatRenewsLeaseAndCancelsOnLoss(t *testing.T) {
	t.Run("renews lease past initial window", func(t *testing.T) {
		db := testdb.Open(t)
		if err := Enqueue(db, "long", "e1", "t1", NextRevision(), nil); err != nil {
			t.Fatal(err)
		}
		q := New(db)
		// Exercise a real expiry window without requiring a database round trip
		// to complete in 120 ms on a shared runner.
		q.leaseDuration = time.Second
		q.heartbeatInterval = 100 * time.Millisecond
		q.RegisterLongRunning("long", 5*time.Second, true, func(ctx context.Context, job *database.Job) error {
			initialLease := *job.LeaseUntil
			timer := time.NewTimer(time.Until(initialLease) + q.heartbeatInterval)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				var current database.Job
				if err := db.First(&current, "id = ?", job.ID).Error; err != nil {
					return err
				}
				if current.LeaseUntil == nil || !current.LeaseUntil.After(time.Now()) {
					t.Errorf("lease was not extended: initial=%s current=%v", initialLease, current.LeaseUntil)
				}
				return nil
			}
		})
		worked, err := q.RunOne(context.Background())
		if !worked || err != nil {
			t.Fatalf("worked=%v err=%v", worked, err)
		}
		var job database.Job
		if err := db.First(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.State != "completed" {
			t.Fatalf("state=%s last_error=%q", job.State, job.LastError)
		}
	})

	t.Run("cancels context when lease is stolen", func(t *testing.T) {
		db := testdb.Open(t)
		if err := Enqueue(db, "long", "e2", "t2", NextRevision(), nil); err != nil {
			t.Fatal(err)
		}
		q := New(db)
		// Expiry must not mask a missed ownership change.
		q.heartbeatInterval = 30 * time.Millisecond
		hijackedLease := time.Now().UTC().Add(10 * time.Minute).Truncate(time.Microsecond)
		q.RegisterLongRunning("long", 2*time.Second, true, func(ctx context.Context, job *database.Job) error {
			if err := db.Model(&database.Job{}).Where("id = ?", job.ID).Update("lease_until", hijackedLease).Error; err != nil {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
				t.Error("heartbeat did not cancel context after lease loss")
				return nil
			}
		})
		worked, err := q.RunOne(context.Background())
		if !worked || !errors.Is(err, ErrLeaseLost) {
			t.Fatalf("worked=%v err=%v, want ErrLeaseLost", worked, err)
		}
		var job database.Job
		if err := db.First(&job).Error; err != nil {
			t.Fatal(err)
		}
		if job.State != "running" || job.LeaseUntil == nil || !job.LeaseUntil.UTC().Equal(hijackedLease) {
			t.Fatalf("hijacker lease overwritten: state=%s lease=%v want=%s", job.State, job.LeaseUntil, hijackedLease)
		}
	})
}

func TestCheckpointAdvancesLeaseAtomicallyAndDetectsLoss(t *testing.T) {
	db := testdb.Open(t)
	if err := Enqueue(db, "bulk", "e1", "t1", NextRevision(), nil); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	job, err := q.claim()
	if err != nil {
		t.Fatal(err)
	}
	firstLease := *job.LeaseUntil

	// Rolled-back checkpoint must leave DB lease and result unchanged.
	sentinel := errors.New("abort")
	_ = db.Transaction(func(tx *gorm.DB) error {
		if _, ok, err := Checkpoint(tx, job, map[string]int{"afterId": 5}, time.Minute); err != nil || !ok {
			t.Fatalf("checkpoint inside tx: ok=%v err=%v", ok, err)
		}
		return sentinel
	})
	var stored database.Job
	db.First(&stored, "id = ?", job.ID)
	if stored.Result != "" || !stored.LeaseUntil.UTC().Equal(firstLease) {
		t.Fatalf("rollback leaked checkpoint: result=%q lease=%v", stored.Result, stored.LeaseUntil)
	}

	// Committed checkpoint advances lease and saves result.
	var nextLease time.Time
	if err := db.Transaction(func(tx *gorm.DB) error {
		var ok bool
		var err error
		nextLease, ok, err = Checkpoint(tx, job, map[string]int{"afterId": 10}, time.Minute)
		if err != nil || !ok {
			t.Fatalf("commit checkpoint: ok=%v err=%v", ok, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Stale lease is rejected.
	if _, ok, err := Checkpoint(db, job, map[string]int{"afterId": 20}, time.Minute); err != nil || ok {
		t.Fatalf("stale lease accepted: ok=%v err=%v", ok, err)
	}
	job.LeaseUntil = &nextLease
	if _, ok, err := Checkpoint(db, job, map[string]int{"afterId": 20}, time.Minute); err != nil || !ok {
		t.Fatalf("fresh lease rejected: ok=%v err=%v", ok, err)
	}

	// Expired lease must not be renewed even when its timestamp still matches the DB row.
	expired := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
	if err := db.Model(&database.Job{}).Where("id = ?", job.ID).Update("lease_until", expired).Error; err != nil {
		t.Fatal(err)
	}
	job.LeaseUntil = &expired
	if _, ok, err := Checkpoint(db, job, map[string]int{"afterId": 30}, time.Minute); err != nil || ok {
		t.Fatalf("expired lease accepted: ok=%v err=%v", ok, err)
	}
}

func TestLongRunningJobHeartbeatPanicFinalizesWithRenewedLease(t *testing.T) {
	db := testdb.Open(t)
	if err := Enqueue(db, "panic-long", "e1", "t-panic", NextRevision(), nil); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	q.heartbeatInterval = 30 * time.Millisecond
	q.RegisterLongRunning("panic-long", 2*time.Second, true, func(ctx context.Context, job *database.Job) error {
		initial := *job.LeaseUntil
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			var cur database.Job
			if err := db.First(&cur, "id = ?", job.ID).Error; err == nil && cur.LeaseUntil != nil && cur.LeaseUntil.After(initial) {
				panic("boom after renewal")
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatal("heartbeat never renewed lease before panic")
		return nil
	})
	worked, err := q.RunOne(context.Background())
	if !worked || err == nil {
		t.Fatalf("worked=%v err=%v, want panic error", worked, err)
	}
	var job database.Job
	if err := db.First(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.State != "pending" || job.LeaseUntil != nil || job.LastError != "worker panic: boom after renewal" {
		t.Fatalf("panicking job left stuck: state=%s lease=%v last_error=%q", job.State, job.LeaseUntil, job.LastError)
	}
}

func TestHeartbeatUncertainCommit(t *testing.T) {
	for _, tc := range []struct {
		name                         string
		rollback, panics, renewAgain bool
	}{
		{name: "committed"},
		{name: "committed before panic", panics: true},
		{name: "rolled back", rollback: true},
		{name: "next renewal after lost reply", renewAgain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := testdb.Open(t)
			if err := Enqueue(db, "long", "e1", "t1", NextRevision(), nil); err != nil {
				t.Fatal(err)
			}
			// The driver can report cancellation both before COMMIT and after
			// PostgreSQL has committed but the reply has not reached the worker.
			renewed := make(chan struct{})
			renewals := 0
			fail := func(tx *gorm.DB) {
				values, ok := tx.Statement.Dest.(map[string]any)
				if !ok || values["lease_until"] == nil || values["state"] != nil {
					return
				}
				renewals++
				if renewals == 1 {
					tx.AddError(context.Canceled)
				}
				if (renewals == 1 && !tc.renewAgain) || (renewals == 2 && tc.renewAgain) {
					close(renewed)
				}
			}
			const commit = "gorm:commit_or_rollback_transaction"
			callback := db.Callback().Update().After(commit)
			if tc.rollback {
				callback = db.Callback().Update().After("gorm:update").Before(commit)
			}
			if err := callback.Register("test:interrupt_renewal", fail); err != nil {
				t.Fatal(err)
			}
			q := New(db)
			q.heartbeatInterval = 10 * time.Millisecond
			q.RegisterLongRunning("long", 5*time.Second, true, func(ctx context.Context, job *database.Job) error {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-renewed:
					if tc.panics {
						panic("after renewal")
					}
					return nil
				}
			})
			worked, err := q.RunOne(t.Context())
			var job database.Job
			if dbErr := db.First(&job).Error; dbErr != nil {
				t.Fatal(dbErr)
			}
			if !worked || job.LeaseUntil != nil {
				t.Fatalf("worked=%v err=%v state=%s lease=%v", worked, err, job.State, job.LeaseUntil)
			}
			if tc.panics {
				if err == nil || job.State != "pending" || job.LastError != "worker panic: after renewal" {
					t.Fatalf("panic: err=%v state=%s last_error=%q", err, job.State, job.LastError)
				}
			} else if err != nil || job.State != "completed" {
				t.Fatalf("err=%v state=%s", err, job.State)
			}
		})
	}
}

func TestWorkerCannotWriteAfterTakeover(t *testing.T) {
	db := testdb.Open(t)
	if err := Enqueue(db, "long", "e1", "t1", NextRevision(), nil); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	var replacement *database.Job
	q.Register("long", func(ctx context.Context, job *database.Job) error {
		// A second worker reclaims the job just before the first one returns.
		if err := db.Model(&database.Job{}).Where("id = ?", job.ID).
			Update("lease_until", time.Now().UTC().Add(-time.Minute)).Error; err != nil {
			return err
		}
		var err error
		replacement, err = New(db).claim()
		if err != nil {
			return err
		}
		// Even a matching timestamp cannot authorize an earlier attempt.
		job.LeaseUntil = replacement.LeaseUntil
		if err := SaveResult(db, job, "stale"); !errors.Is(err, ErrLeaseLost) {
			t.Errorf("stale result: %v, want ErrLeaseLost", err)
		}
		if _, ok, err := Checkpoint(db, job, "stale", time.Minute); err != nil || ok {
			t.Errorf("stale checkpoint: ok=%v err=%v", ok, err)
		}
		return nil
	})
	if worked, err := q.RunOne(t.Context()); !worked || !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("worked=%v err=%v, want ErrLeaseLost", worked, err)
	}
	var job database.Job
	if err := db.First(&job).Error; err != nil {
		t.Fatal(err)
	}
	if job.State != "running" || job.Result != "" || job.Attempts != 2 || job.LeaseUntil == nil || !job.LeaseUntil.Equal(*replacement.LeaseUntil) {
		t.Fatalf("new owner's job changed: %+v", job)
	}
}

func TestLongRunningJobHeartbeatCancelsAtLeaseDeadline(t *testing.T) {
	db := testdb.Open(t)
	if err := Enqueue(db, "deadline-long", "e1", "t-deadline", NextRevision(), nil); err != nil {
		t.Fatal(err)
	}
	q := New(db)
	q.leaseDuration = 80 * time.Millisecond
	q.heartbeatInterval = 5 * time.Second // misses the initial deadline
	q.RegisterLongRunning("deadline-long", 2*time.Second, true, func(ctx context.Context, job *database.Job) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
			t.Error("context was not cancelled at lease expiry")
			return nil
		}
	})
	worked, err := q.RunOne(context.Background())
	if !worked || !errors.Is(err, ErrLeaseLost) {
		t.Fatalf("worked=%v err=%v, want ErrLeaseLost", worked, err)
	}
}
