package users

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gowave/internal/database"
	"gowave/internal/jobs"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestLifecycleRevokeAndTransactionalOutbox(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Create(&database.Node{UUID: "offline", Name: "offline", Address: "offline.example"}).Error; err != nil {
		t.Fatal(err)
	}
	s := NewService(db)
	u, err := s.Create(CreateUserDTO{Username: "life-user", ExpireAt: time.Now().UTC().Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	old := *u
	var count int64
	db.Model(&database.Job{}).Count(&count)
	if count != 1 {
		t.Fatal("create did not enqueue offline node")
	}
	if err := s.BulkUpdate([]uint64{u.ID}, map[string]interface{}{"status": "LIMITED"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetTraffic(u.ID); err != nil {
		t.Fatal(err)
	}
	u, _ = s.GetByID(u.ID)
	if u.Status != "ACTIVE" {
		t.Fatal("reset did not reactivate")
	}
	if _, err := s.Revoke(u.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	u, _ = s.GetByID(u.ID)
	if u.ShortUUID == old.ShortUUID || u.VlessUUID == old.VlessUUID || u.TrojanPassword == old.TrojanPassword || u.SsPassword == old.SsPassword || u.SubRevokedAt == nil || u.Status != "ACTIVE" {
		t.Fatal("revoke did not rotate credentials")
	}
	db.Model(&database.Job{}).Count(&count)
	if count != 4 {
		t.Fatalf("expected four revisions, got %d", count)
	}
	before := u.Revision
	if err := s.BulkUpdateSquads([]uint64{u.ID}, []string{"missing-squad"}); err == nil {
		t.Fatal("accepted missing squad")
	}
	u, _ = s.GetByID(u.ID)
	db.Model(&database.Job{}).Count(&count)
	if u.Revision != before || count != 4 {
		t.Fatal("failed mutation or job not rolled back")
	}
	if err := s.Delete(u.ID); err != nil {
		t.Fatal(err)
	}
	db.Model(&database.Job{}).Count(&count)
	if count != 5 {
		t.Fatal("delete tombstone missing")
	}
}

func TestBulkResetTrafficQueuesOnlyReactivatedUsers(t *testing.T) {
	for _, mode := range []string{"selected", "all"} {
		t.Run(mode, func(t *testing.T) {
			db := setupTestDB(t)
			for _, node := range []database.Node{
				{UUID: "offline", Name: "offline", Address: "offline.example"},
				{UUID: "disabled", Name: "disabled", Address: "disabled.example", IsDisabled: true},
			} {
				if err := db.Create(&node).Error; err != nil {
					t.Fatal(err)
				}
			}
			now := time.Now().UTC()
			batchSize := bulkUserBatchSize(db)
			users := make([]database.User, batchSize+3)
			for i := range users {
				name := fmt.Sprintf("reset-%016d", i)
				users[i] = database.User{
					Username: name, ShortUUID: name, Status: "ACTIVE", VlessUUID: name,
					ExpireAt: now.Add(time.Hour), LastTriggeredThreshold: 80, Revision: 1,
				}
			}
			users[1].Status = "DISABLED"
			users[batchSize].Status = "LIMITED"
			users[batchSize+1].Status = "LIMITED"
			users[batchSize+1].ExpireAt = now.Add(-time.Hour)
			if err := db.CreateInBatches(&users, 100).Error; err != nil {
				t.Fatal(err)
			}
			traffic := make([]database.UserTraffic, len(users))
			ids := make([]uint64, 0, len(users))
			for i, user := range users {
				traffic[i] = database.UserTraffic{ID: user.ID, UsedTrafficBytes: 80, LifetimeUsedTrafficBytes: 100}
				if i < len(users)-1 {
					ids = append(ids, user.ID)
				}
			}
			if err := db.CreateInBatches(&traffic, 100).Error; err != nil {
				t.Fatal(err)
			}
			svc := NewService(db)
			var err error
			if mode == "all" {
				err = svc.BulkAllResetTraffic()
			} else {
				err = svc.BulkResetTraffic(append(ids, ids[0], ids[0]))
			}
			if err != nil {
				t.Fatal(err)
			}
			var updated []database.User
			if err := db.Preload("Traffic").Order("id").Find(&updated).Error; err != nil {
				t.Fatal(err)
			}
			for i, u := range updated {
				wantStatus := users[i].Status
				switch i {
				case batchSize:
					wantStatus = "ACTIVE"
				case batchSize + 1:
					wantStatus = "EXPIRED"
				}
				if mode == "selected" && i == len(users)-1 {
					if u.Revision != 1 || u.Traffic.UsedTrafficBytes != 80 || u.LastTrafficResetAt != nil {
						t.Fatalf("unselected user changed: %+v", u)
					}
					continue
				}
				if u.Status != wantStatus || u.Revision != 2 || u.Traffic.UsedTrafficBytes != 0 ||
					u.Traffic.LifetimeUsedTrafficBytes != 100 || u.LastTrafficResetAt == nil || u.LastTriggeredThreshold != 0 {
					t.Fatalf("user %d after reset: status=%s, revision=%d, traffic=%+v, threshold=%d, reset=%v",
						u.ID, u.Status, u.Revision, u.Traffic, u.LastTriggeredThreshold, u.LastTrafficResetAt)
				}
			}
			var queued []database.Job
			if err := db.Find(&queued).Error; err != nil {
				t.Fatal(err)
			}
			if len(queued) != 1 || queued[0].Kind != jobs.UserSyncBulk || queued[0].Target != "offline" {
				t.Fatalf("expected one job for the reactivated user on the offline node, got %+v", queued)
			}
			var entries []jobs.UserSync
			if err := json.Unmarshal([]byte(queued[0].Payload), &entries); err != nil || len(entries) != 1 || entries[0].ID != users[batchSize].ID {
				t.Fatalf("unexpected user batch %s: %v", queued[0].Payload, err)
			}
		})
	}
}

func TestSetStatusForRechecksEligibilityAndQueuesOneBatch(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Create(&database.Node{UUID: "offline", Name: "offline", Address: "offline.example"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	users := []database.User{
		{Username: "expired-first", ShortUUID: "expired-first", VlessUUID: "first", ExpireAt: now.Add(-time.Minute)},
		{Username: "expired-second", ShortUUID: "expired-second", VlessUUID: "second", ExpireAt: now.Add(-time.Minute)},
		{Username: "renewed", ShortUUID: "renewed", VlessUUID: "renewed", ExpireAt: now.Add(time.Minute)},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	eligible := func(q *gorm.DB) *gorm.DB { return q.Where("status = 'ACTIVE' AND expire_at < ?", now) }
	ids := []uint64{users[2].ID, users[0].ID, users[1].ID, users[0].ID}
	if err := NewService(db).SetStatusFor(ids, "EXPIRED", false, eligible); err != nil {
		t.Fatal(err)
	}
	var stored []database.User
	if err := db.Order("id").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if len(stored) != 3 || stored[0].Status != "EXPIRED" || stored[1].Status != "EXPIRED" || stored[2].Status != "ACTIVE" {
		t.Fatalf("unexpected states after status update: %+v", stored)
	}
	var queued []database.Job
	if err := db.Find(&queued).Error; err != nil {
		t.Fatal(err)
	}
	if len(queued) != 1 || queued[0].Kind != jobs.UserSyncBulk || queued[0].Target != "offline" {
		t.Fatalf("expected one bulk job, got %+v", queued)
	}
	var entries []jobs.UserSync
	if err := json.Unmarshal([]byte(queued[0].Payload), &entries); err != nil || len(entries) != 2 ||
		entries[0].ID != users[0].ID || entries[1].ID != users[1].ID {
		t.Fatalf("unexpected user batch %s: %v", queued[0].Payload, err)
	}
}

func TestBulkExtendAndEditQueueOnlyAccessChanges(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Create(&database.Node{UUID: "offline", Name: "offline", Address: "offline.example"}).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	users := []database.User{
		{Username: "active", ShortUUID: "active", Status: "ACTIVE", VlessUUID: "active", ExpireAt: now.Add(time.Hour)},
		{Username: "restored", ShortUUID: "restored", Status: "EXPIRED", VlessUUID: "restored", ExpireAt: now.Add(-time.Hour)},
		{Username: "old", ShortUUID: "old", Status: "EXPIRED", VlessUUID: "old", ExpireAt: now.AddDate(0, 0, -3)},
		{Username: "disabled", ShortUUID: "disabled", Status: "DISABLED", VlessUUID: "disabled", ExpireAt: now.Add(-time.Hour)},
	}
	if err := db.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewService(db)
	if err := svc.BulkAllUpdate(map[string]interface{}{"description": "batch"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.BulkAllExtendExpirationDate(2); err != nil {
		t.Fatal(err)
	}
	var stored []database.User
	if err := db.Order("id").Find(&stored).Error; err != nil {
		t.Fatal(err)
	}
	wantStatus := []string{"ACTIVE", "ACTIVE", "EXPIRED", "DISABLED"}
	for i, user := range stored {
		if user.Status != wantStatus[i] || !user.ExpireAt.Equal(users[i].ExpireAt.AddDate(0, 0, 2)) ||
			user.Description != "batch" || user.Revision != users[i].Revision+2 {
			t.Fatalf("unexpected state after bulk edit and extension: %+v", user)
		}
	}
	var queued []database.Job
	if err := db.Find(&queued).Error; err != nil {
		t.Fatal(err)
	}
	if len(queued) != 1 || queued[0].Kind != jobs.UserSyncBulk {
		t.Fatalf("expected one batch for restored access, got %+v", queued)
	}
	var entries []jobs.UserSync
	if err := json.Unmarshal([]byte(queued[0].Payload), &entries); err != nil || len(entries) != 1 || entries[0].ID != users[1].ID {
		t.Fatalf("unexpected user batch %s: %v", queued[0].Payload, err)
	}
}

func TestPostgresBulkExtensionUsesUTCDays(t *testing.T) {
	db := setupTestDB(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("requires PostgreSQL session timezone")
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	if err := db.Exec("SET TIME ZONE 'America/New_York'").Error; err != nil {
		t.Fatal(err)
	}
	expiration := time.Date(2026, 3, 8, 6, 30, 0, 123456000, time.UTC)
	user := database.User{Username: "spring", ShortUUID: "spring", ExpireAt: expiration}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := NewService(db).BulkAllExtendExpirationDate(1); err != nil {
		t.Fatal(err)
	}
	var saved database.User
	if err := db.First(&saved, user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if want := expiration.AddDate(0, 0, 1); !saved.ExpireAt.Equal(want) {
		t.Fatalf("expire_at = %s, want %s", saved.ExpireAt, want)
	}
}

type statementCounter struct {
	logger.Interface
	count int
}

func (c *statementCounter) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	c.count++
}

func TestUpdateLoadsOnceAndKeepsPreviousCredential(t *testing.T) {
	db := setupTestDB(t)
	if err := db.Create(&database.Node{UUID: "offline", Name: "offline", Address: "offline.example"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.InternalSquad{UUID: "squad", Name: "Squad"}).Error; err != nil {
		t.Fatal(err)
	}
	created, err := NewService(db).Create(CreateUserDTO{Username: "patched", ExpireAt: time.Now().UTC().Add(24 * time.Hour), ActiveInternalSquads: []string{"squad"}})
	if err != nil {
		t.Fatal(err)
	}
	counter := &statementCounter{Interface: logger.Discard}
	s := NewService(db.Session(&gorm.Session{Logger: counter}))

	updated, err := s.Update(created.ID, map[string]interface{}{"description": "changed"})
	if err != nil {
		t.Fatal(err)
	}
	// UPDATE, the row, traffic, squads, target nodes and the outbox insert.
	if counter.count > 6 {
		t.Fatalf("update issued %d statements, want at most 6", counter.count)
	}
	stored, err := NewService(db).GetByID(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(FormatUser(updated, "sub.example"))
	want, _ := json.Marshal(FormatUser(stored, "sub.example"))
	if string(got) != string(want) || updated.Description != "changed" || len(updated.ActiveInternalSquads) != 1 {
		t.Fatalf("update returned\n%s\nwant\n%s", got, want)
	}
	previousOf := func(revision uint64) string {
		var job database.Job
		if err := db.Where("kind = ? AND revision = ?", "user-sync", revision).First(&job).Error; err != nil {
			t.Fatal(err)
		}
		var payload jobs.UserSync
		if err := json.Unmarshal([]byte(job.Payload), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.PreviousUUID
	}
	if previous := previousOf(updated.Revision); previous != created.VlessUUID {
		t.Fatalf("unchanged credential: previous %q, want %q", previous, created.VlessUUID)
	}

	rotated, err := s.Update(created.ID, map[string]interface{}{"vlessUuid": "6f1d8c2e-0b7a-4c55-9f3e-2a4b6c8d0e1f"})
	if err != nil {
		t.Fatal(err)
	}
	if previous := previousOf(rotated.Revision); previous != created.VlessUUID || rotated.VlessUUID == created.VlessUUID {
		t.Fatalf("rotated credential: previous %q, want %q", previous, created.VlessUUID)
	}
	if _, err := s.Update(created.ID+100, map[string]interface{}{"description": "missing"}); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Fatalf("missing user: %v", err)
	}
}
