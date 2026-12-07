package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gowave/internal/logx"
)

// IsRetryableTransactionError identifies PostgreSQL transactions that were
// aborted by concurrent work (deadlock, serialization failure, or lock timeout)
// and can be retried from the beginning.
func IsRetryableTransactionError(err error) bool {
	var state interface{ SQLState() string }
	if !errors.As(err, &state) {
		return false
	}
	switch state.SQLState() {
	case "40P01", "40001", "55P03":
		return true
	default:
		return false
	}
}

// SetLocalLockTimeout bounds how long statements inside a PostgreSQL transaction
// wait for row or table locks. It is a no-op on SQLite.
func SetLocalLockTimeout(tx *gorm.DB, timeout time.Duration) error {
	if tx == nil || tx.Dialector.Name() != "postgres" || timeout <= 0 {
		return nil
	}
	ms := timeout.Milliseconds()
	if ms < 1 {
		ms = 1
	}
	return tx.Exec("SELECT set_config('lock_timeout', ?, true)", fmt.Sprintf("%dms", ms)).Error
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

// OpenPostgresSession opens a dedicated PostgreSQL session outside the
// application pool, honoring DATABASE_DIRECT_URL when configured and aligning
// search_path to match the pool's current_schema(). Returns (nil, nil) on SQLite.
func OpenPostgresSession(ctx context.Context, db *gorm.DB) (*pgx.Conn, error) {
	dialect, ok := db.Dialector.(*postgres.Dialector)
	if !ok {
		return nil, nil
	}
	directURL := PostgresDirectURL(db)
	dsn := directURL
	if dsn == "" {
		dsn = dialect.DSN
	}
	var poolSchema string
	if directURL != "" {
		if err := db.WithContext(ctx).Raw(`SELECT current_schema()`).Scan(&poolSchema).Error; err != nil {
			return nil, fmt.Errorf("read pool schema: %w", err)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return nil, err
	}
	if directURL != "" && poolSchema != "" {
		var connSchema string
		if err := conn.QueryRow(ctx, `SELECT coalesce(current_schema(), '')`).Scan(&connSchema); err != nil {
			_ = conn.Close(context.Background())
			return nil, fmt.Errorf("read direct session schema: %w", err)
		}
		if connSchema != poolSchema {
			if _, err := conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{poolSchema}.Sanitize()); err != nil {
				_ = conn.Close(context.Background())
				return nil, fmt.Errorf("set direct session schema %q: %w", poolSchema, err)
			}
			if err := conn.QueryRow(ctx, `SELECT coalesce(current_schema(), '')`).Scan(&connSchema); err != nil {
				_ = conn.Close(context.Background())
				return nil, fmt.Errorf("verify direct session schema: %w", err)
			}
			if connSchema != poolSchema {
				_ = conn.Close(context.Background())
				return nil, fmt.Errorf("direct PostgreSQL session schema %q does not match pool schema %q", connSchema, poolSchema)
			}
		}
	}
	return conn, nil
}

// RunPostgresSession reconnects a session-scoped operation without reserving
// one of the HTTP/worker pool's connections. SQLite has no such session.
func RunPostgresSession(ctx context.Context, db *gorm.DB, name string, run func(context.Context, *pgx.Conn) error) {
	if _, ok := db.Dialector.(*postgres.Dialector); !ok {
		return
	}
	for ctx.Err() == nil {
		connect, cancel := context.WithTimeout(ctx, 5*time.Second)
		conn, err := OpenPostgresSession(connect, db)
		cancel()
		if err == nil && conn != nil {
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
