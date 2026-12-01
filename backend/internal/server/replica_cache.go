package server

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/logx"
	"gowave/internal/middleware"
	"gowave/internal/subscription"
)

type replicaCacheChange struct {
	Schema string   `json:"schema"`
	Scope  string   `json:"scope"`
	IDs    []uint64 `json:"ids"`
}

func runReplicaCacheListener(ctx context.Context, db *gorm.DB, subscriptions *subscription.Handler, auth *middleware.Authenticator) {
	database.RunPostgresSession(ctx, db, "cache notification", func(ctx context.Context, conn *pgx.Conn) error {
		return listenReplicaCaches(ctx, conn, database.PostgresCacheOrigin(db), func(change replicaCacheChange) {
			change.invalidate(subscriptions, auth)
		})
	})
}

func (change replicaCacheChange) invalidate(subscriptions *subscription.Handler, auth *middleware.Authenticator) {
	switch change.Scope {
	case "all":
		subscriptions.InvalidateConfig()
		subscriptions.InvalidateUsers(nil)
		auth.Invalidate()
	case "subscription":
		subscriptions.InvalidateConfig()
	case "subscription-users":
		subscriptions.InvalidateConfig()
		subscriptions.InvalidateUsers(nil)
	case "all-users":
		subscriptions.InvalidateUsers(nil)
	case "user-ids":
		if len(change.IDs) > 0 {
			subscriptions.InvalidateUsers(change.IDs)
		}
	case "auth":
		auth.Invalidate()
	}
}

func listenReplicaCaches(ctx context.Context, conn *pgx.Conn, origin string, apply func(replicaCacheChange)) error {
	setup, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var schema string
	if err := conn.QueryRow(setup, `SELECT current_schema()`).Scan(&schema); err != nil {
		return err
	}
	if _, err := conn.Exec(setup, `SELECT set_config('application_name', gowave_cache_listener_prefix(current_schema()) || $1, false)`, origin); err != nil {
		return err
	}
	// A writer may have skipped a notification before this listener appeared.
	// Drain those transactions before clearing the cache. Writers that see
	// this lock queued or held send a notification instead of waiting.
	if _, err := conn.Exec(setup, `SELECT pg_advisory_xact_lock(hashtext('gowave-cache-ready'), hashtext(current_schema()))`); err != nil {
		return err
	}
	if _, err := conn.Exec(setup, `LISTEN gowave_cache`); err != nil {
		return err
	}
	// The listener is ready before clearing caches, so commits between the
	// last connection and this one cannot leave entries indefinitely stale.
	apply(replicaCacheChange{Schema: schema, Scope: "all"})
	for {
		notification, err := conn.WaitForNotification(ctx)
		if err != nil {
			apply(replicaCacheChange{Schema: schema, Scope: "all"})
			return err
		}
		var change replicaCacheChange
		if err := json.Unmarshal([]byte(notification.Payload), &change); err != nil {
			logx.Warnf("database", "read cache notification: %v", err)
			continue
		}
		if change.Schema == schema {
			apply(change)
		}
	}
}
