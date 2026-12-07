package server

import (
	"context"
	"testing"
	"time"

	"gowave/internal/testdb"
)

func TestPostgresBackgroundLeadershipFailsOver(t *testing.T) {
	db := testdb.Open(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("requires PostgreSQL advisory locks")
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	first, stopFirst := context.WithCancel(ctx)
	defer stopFirst()
	firstStarted, firstDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(firstDone)
		runBackgroundLeader(first, db, func(leader context.Context) {
			close(firstStarted)
			<-leader.Done()
		})
	}()
	await := func(event <-chan struct{}, message string) {
		t.Helper()
		select {
		case <-event:
		case <-ctx.Done():
			t.Fatal(message)
		}
	}
	await(firstStarted, "first instance did not acquire leadership")
	if err := db.WithContext(ctx).Exec("SELECT 1").Error; err != nil {
		t.Fatalf("leader reserved the application's only pool connection: %v", err)
	}
	secondStarted, secondDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(secondDone)
		runBackgroundLeader(ctx, db, func(leader context.Context) {
			close(secondStarted)
			<-leader.Done()
		})
	}()
	select {
	case <-secondStarted:
		t.Fatal("two instances acquired leadership in the same schema")
	case <-time.After(2200 * time.Millisecond):
	}
	stopFirst()
	await(firstDone, "first instance did not release the session")
	await(secondStarted, "second instance did not take over")
	cancel()
	<-secondDone
}
