package database

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Init(driver string, databaseURL string) (*gorm.DB, error) {
	var dialector gorm.Dialector
	var cacheOrigin string

	isPostgres := strings.ToLower(driver) == "postgres" || strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://")
	if isPostgres {
		cacheOrigin = uuid.NewString()
		dialector = postgres.New(postgres.Config{DSN: databaseURL, OptionOpenDB: []stdlib.OptionOpenDB{
			stdlib.OptionBeforeConnect(func(_ context.Context, cfg *pgx.ConnConfig) error {
				// pgx gives each connection a shallow copy of the connector config.
				params := make(map[string]string, len(cfg.RuntimeParams)+1)
				maps.Copy(params, cfg.RuntimeParams)
				params["application_name"] = "gw-pool:" + cacheOrigin
				cfg.RuntimeParams = params
				return nil
			}),
		}})
	} else {
		dialector = sqlite.Open(databaseURL)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
		// Timestamps are stored in UTC so SQLite's text comparison orders them
		// correctly and API output matches upstream's ISO "Z" strings.
		NowFunc: func() time.Time { return time.Now().UTC() },
	})
	if err != nil {
		return nil, err
	}

	sqlDB, err := db.DB()
	if err == nil {
		pool := &commitPool{DB: sqlDB, cacheOrigin: cacheOrigin}
		db.ConnPool, db.Statement.ConnPool = pool, pool
		if !isPostgres {
			// SQLite in concurrent environment: limit to 1 open connection to avoid database is locked
			sqlDB.SetMaxOpenConns(1)
			sqlDB.SetMaxIdleConns(1)
			if err := db.Exec("PRAGMA journal_mode = WAL").Error; err != nil {
				return nil, err
			}
			if err := db.Exec("PRAGMA busy_timeout = 5000").Error; err != nil {
				return nil, err
			}
			if err := db.Exec("PRAGMA synchronous = NORMAL").Error; err != nil {
				return nil, err
			}
			if err := db.Exec("PRAGMA foreign_keys = ON").Error; err != nil {
				return nil, err
			}
			_ = FixPermissions(databaseURL)
		} else {
			SetMaxConnections(db, DefaultMaxConnections)
			sqlDB.SetConnMaxIdleTime(10 * time.Minute)
			sqlDB.SetConnMaxLifetime(time.Hour)
		}
	}

	return db, nil
}

// PostgresCacheOrigin identifies the pool whose local cache the listener owns.
func PostgresCacheOrigin(db *gorm.DB) string {
	pool, _ := db.ConnPool.(*commitPool)
	if pool == nil {
		return ""
	}
	return pool.cacheOrigin
}

// SetDirectURL configures the direct PostgreSQL DSN used for session-scoped
// connections (cache LISTEN and leader advisory locks) when DATABASE_URL routes
// through a transaction pooler such as PgBouncer.
func SetDirectURL(db *gorm.DB, directURL string) {
	pool, _ := db.ConnPool.(*commitPool)
	if pool == nil {
		return
	}
	pool.directURL = strings.TrimSpace(directURL)
}

// PostgresDirectURL returns the session-connection DSN override, if configured.
func PostgresDirectURL(db *gorm.DB) string {
	pool, _ := db.ConnPool.(*commitPool)
	if pool == nil {
		return ""
	}
	return pool.directURL
}

// DefaultMaxConnections is the PostgreSQL pool size unless DB_MAX_CONNECTIONS
// overrides it.
const DefaultMaxConnections = 20

// SetMaxConnections sizes the PostgreSQL pool. Idle connections are kept up to
// the same limit: with fewer, bursts above the idle limit close connections and
// the next burst makes PostgreSQL fork new backends (thousands per minute under
// load). Each kept backend costs a few MB, so the limit also bounds memory.
func SetMaxConnections(db *gorm.DB, n int) {
	sqlDB, err := db.DB()
	if err != nil || n < 1 || db.Dialector.Name() != "postgres" {
		return
	}
	sqlDB.SetMaxOpenConns(n)
	sqlDB.SetMaxIdleConns(n)
}
