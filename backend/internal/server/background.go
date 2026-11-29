package server

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
	"gowave/internal/database"
)

func runBackgroundLeader(ctx context.Context, db *gorm.DB, run func(context.Context)) {
	if db.Dialector.Name() != "postgres" {
		run(ctx)
		return
	}
	database.RunPostgresSession(ctx, db, "background leader", func(ctx context.Context, conn *pgx.Conn) error {
		return holdBackgroundLeadership(ctx, conn, run)
	})
}

func holdBackgroundLeadership(ctx context.Context, conn *pgx.Conn, run func(context.Context)) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		var acquired bool
		err := conn.QueryRow(check, `SELECT pg_try_advisory_lock(hashtext('gowave-background'), hashtext(current_schema()))`).Scan(&acquired)
		cancel()
		if err != nil {
			return err
		}
		if acquired {
			break
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}

	leader, stop := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		run(leader)
	}()
	defer func() {
		stop()
		// Close the connection and release its lock after local tasks drain.
		<-stopped
	}()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-stopped:
			return nil
		case <-ticker.C:
			check, cancel := context.WithTimeout(ctx, 2*time.Second)
			err := conn.Ping(check)
			cancel()
			if err != nil {
				return err
			}
		}
	}
}
