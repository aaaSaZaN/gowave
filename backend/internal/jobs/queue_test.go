package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/testdb"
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
