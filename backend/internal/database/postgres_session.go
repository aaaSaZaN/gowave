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

// IsRetryableTransactionError identifies PostgreSQL transactions that were
// aborted by concurrent work and can be retried from the beginning.
func IsRetryableTransactionError(err error) bool {
	var state interface{ SQLState() string }
	if !errors.As(err, &state) {
		return false
	}
	return state.SQLState() == "40P01" || state.SQLState() == "40001"
}

// HasPostgresReplica checks for another panel listening in the same schema.
func HasPostgresReplica(ctx context.Context, db *gorm.DB) (bool, error) {
	var hasReplica bool
	err := db.WithContext(ctx).Raw(`SELECT EXISTS (
		SELECT 1 FROM gowave_cache_listeners(current_schema()) AS listener
		WHERE listener <> gowave_cache_listener_prefix(current_schema()) || ?
	)`, PostgresCacheOrigin(db)).Scan(&hasReplica).Error
	return hasReplica, err
}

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
