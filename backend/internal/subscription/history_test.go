package subscription

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gowave/internal/database"
)

func TestHistoryWriterBatchesTrimsAndDrains(t *testing.T) {
	db, user := subscriptionDB(t)
	writer := newHistoryWriter(db)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { writer.Run(ctx); close(done) }()
	for !writer.isRunning() {
		time.Sleep(time.Millisecond)
	}

	// PostgreSQL keeps microseconds.
	base := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Hour)
	for i := 0; i < 30; i++ {
		agent := "agent"
		writer.add(database.UserSubscriptionRequestHistory{UserID: user.ID, UserAgent: &agent,
			SrrResponseType: "XRAY_JSON", RequestAt: base.Add(time.Duration(i) * time.Second)})
	}
	cancel()
	<-done
	writer.Wait(time.Second)

	var rows []database.UserSubscriptionRequestHistory
	if err := db.Where("user_id = ?", user.ID).Order("request_at ASC").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != historyKeep {
		t.Fatalf("kept %d rows, want %d", len(rows), historyKeep)
	}
	if oldest := base.Add(6 * time.Second); !rows[0].RequestAt.Equal(oldest) {
		t.Errorf("oldest kept row at %v, want %v (the 6 oldest are trimmed)", rows[0].RequestAt, oldest)
	}

	// After the writer stopped, rows are written inline instead of queued.
	agent := "late"
	writer.add(database.UserSubscriptionRequestHistory{UserID: user.ID, UserAgent: &agent, SrrResponseType: "XRAY_JSON", RequestAt: time.Now().UTC()})
	var late int64
	db.Model(&database.UserSubscriptionRequestHistory{}).Where("user_agent = ?", "late").Count(&late)
	if late != 1 {
		t.Errorf("row added after shutdown was not written inline")
	}
}

func TestHistoryTrimRetriesWithoutDuplicatingTheInsert(t *testing.T) {
	db, user := subscriptionDB(t)
	writer := newHistoryWriter(db)
	base := time.Now().UTC().Truncate(time.Microsecond)
	batch := make([]database.UserSubscriptionRequestHistory, historyKeep+1)
	for i := range batch {
		batch[i] = database.UserSubscriptionRequestHistory{UserID: user.ID, RequestAt: base.Add(time.Duration(i) * time.Second)}
	}
	var attempts atomic.Int32
	if err := db.Callback().Raw().Before("gorm:raw").Register("test:deadlock_once", func(tx *gorm.DB) {
		if strings.Contains(tx.Statement.SQL.String(), "DELETE FROM user_subscription_request_history") && attempts.Add(1) == 1 {
			tx.AddError(&pgconn.PgError{Code: "40P01", Message: "forced deadlock"})
		}
	}); err != nil {
		t.Fatal(err)
	}
	writer.write(batch)

	var kept []database.UserSubscriptionRequestHistory
	if err := db.Order("request_at").Find(&kept, "user_id = ?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if attempts.Load() != 2 || len(kept) != historyKeep {
		t.Fatalf("trim attempts = %d, rows = %d", attempts.Load(), len(kept))
	}
	for i, row := range kept {
		want := base.Add(time.Duration(i+1) * time.Second)
		if !row.RequestAt.Equal(want) {
			t.Fatalf("row %d requested at %v, want %v", i, row.RequestAt, want)
		}
	}
}
