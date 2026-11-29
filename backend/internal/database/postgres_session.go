package database

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gowave/internal/logx"
)

// RunPostgresSession reconnects a session-scoped operation without reserving
// one of the HTTP/worker pool's connections. SQLite has no such session.
func RunPostgresSession(ctx context.Context, db *gorm.DB, name string, run func(context.Context, *pgx.Conn) error) {
	dialect, ok := db.Dialector.(*postgres.Dialector)
	if !ok {
		return
	}
	for ctx.Err() == nil {
		connect, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, err := pgx.Connect(connect, dialect.DSN)
		cancel()
		if err == nil {
			err = run(ctx, conn)
			closing, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = conn.Close(closing)
			cancel()
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			logx.Warnf("database", "%s session interrupted: %v", name, err)
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
