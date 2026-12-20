package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gowave/internal/auth"
	"gowave/internal/database"
	"gowave/internal/middleware"
	"gowave/internal/subscription"
	"gowave/internal/testdb"
)

func TestPostgresReplicaCachesFollowCommittedWrites(t *testing.T) {
	writer := testdb.Open(t)
	dialect, ok := writer.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL notifications")
	}
	replica, err := database.Init("postgres", dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := replica.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const secret = "private-test-secret-at-least-32-characters"
	users := []database.User{
		{ShortUUID: "changed", Username: "changed", ExpireAt: time.Now().Add(time.Hour)},
		{ShortUUID: "untouched", Username: "untouched", ExpireAt: time.Now().Add(time.Hour)},
	}
	if err := writer.Create(&users).Error; err != nil {
		t.Fatal(err)
	}
	token := database.ApiToken{UUID: "replica-token", Name: "replica-token", Scopes: database.StringArray{"users:read"}, ExpireAt: time.Now().Add(time.Hour)}
	if err := writer.Create(&token).Error; err != nil {
		t.Fatal(err)
	}
	jwt, err := auth.GenerateToken(token.UUID, "", "API", secret, 1)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	subscriptions := subscription.NewHandler(replica, "sub.example", 100, time.Minute)
	permissions := middleware.NewAuthenticator(secret, replica)
	events := make(chan replicaCacheChange, 16)
	done := make(chan error, 1)
	go func() {
		done <- listenReplicaCaches(ctx, conn, database.PostgresCacheOrigin(replica), func(change replicaCacheChange) {
			change.invalidate(subscriptions, permissions)
			select {
			case events <- change:
			case <-ctx.Done():
			}
		})
	}()
	defer func() {
		cancel()
		<-done
	}()
	next := func(scope string) replicaCacheChange {
		t.Helper()
		select {
		case change := <-events:
			if change.Scope != scope {
				t.Fatalf("expected %q change, got %+v", scope, change)
			}
			return change
		case <-ctx.Done():
			t.Fatalf("no %q cache change: %v", scope, ctx.Err())
			return replicaCacheChange{}
		}
	}
	next("all")

	reads := make(map[string]int)
	if err := replica.Callback().Query().Before("gorm:query").Register("test:replica_cache_reads", func(tx *gorm.DB) {
		reads[tx.Statement.Table]++
	}); err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/api/sub/{shortUuid}/info", subscriptions.GetSubscriptionInfo)
	router.With(permissions.Wrap).Get("/api/users", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	get := func(path string, code int, text string) {
		t.Helper()
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("Authorization", "Bearer "+jwt)
		router.ServeHTTP(response, request)
		if response.Code != code || !strings.Contains(response.Body.String(), text) {
			t.Fatalf("GET %s got %d %s, want %d containing %q", path, response.Code, response.Body, code, text)
		}
	}
	get("/api/sub/changed/info", 200, `"userStatus":"ACTIVE"`)
	get("/api/sub/untouched/info", 200, `"userStatus":"ACTIVE"`)
	get("/api/users", 204, "")
	userReads := reads["users"]

	rollback := errors.New("rollback")
	if err := writer.Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(&token).Error; err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	if err := writer.Model(&database.User{}).Where("id = ?", users[0].ID).Update("status", "DISABLED").Error; err != nil {
		t.Fatal(err)
	}
	if change := next("user-ids"); !slices.Equal(change.IDs, []uint64{users[0].ID}) {
		t.Fatalf("unexpected user IDs %v", change.IDs)
	}
	get("/api/sub/changed/info", 200, `"userStatus":"DISABLED"`)
	get("/api/sub/untouched/info", 200, `"userStatus":"ACTIVE"`)
	if reads["users"] != userReads+1 {
		t.Fatal("unrelated user was evicted")
	}
	get("/api/users", 204, "")
	if reads["api_tokens"] != 1 {
		t.Fatal("rolled-back deletion evicted permissions")
	}
	if err := writer.Delete(&token).Error; err != nil {
		t.Fatal(err)
	}
	next("auth")
	get("/api/users", 401, "")

	settingsReads := reads["subscription_settings"]
	if err := writer.Exec("UPDATE subscription_settings SET randomize_hosts = TRUE").Error; err != nil {
		t.Fatal(err)
	}
	next("subscription")
	get("/api/sub/untouched/info", 200, `"userStatus":"ACTIVE"`)
	if reads["subscription_settings"] != settingsReads+1 {
		t.Fatal("subscription settings were not refreshed")
	}

	// Exercise the payload limit with more than two batches of 19-digit IDs.
	if err := writer.Exec(`INSERT INTO users (id, short_uuid, username) SELECT
		9000000000000000000 + i, 'batch-' || i, 'batch-' || i FROM generate_series(1, 407) AS i`).Error; err != nil {
		t.Fatal(err)
	}
	var affected []uint64
	for range 3 {
		affected = append(affected, next("user-ids").IDs...)
	}
	slices.Sort(affected)
	if len(affected) != 407 {
		t.Fatalf("received %d of 407 user IDs", len(affected))
	}
	for i, id := range affected {
		if id != 9000000000000000001+uint64(i) {
			t.Fatalf("unexpected ID %d at index %d", id, i)
		}
	}
}

func TestPostgresCacheNotificationsFollowReplicaPresence(t *testing.T) {
	writer := testdb.Open(t)
	dialect, ok := writer.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL notifications")
	}
	user := database.User{ShortUUID: "presence", Username: "presence", ExpireAt: time.Now().Add(time.Hour)}
	if err := writer.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	replica, err := database.Init("postgres", dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := replica.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	legacy, err := pgx.Connect(ctx, dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close(context.Background())
	// A legacy listener has no schema marker. Concurrent copies of this
	// particular test must not change each other's single-listener count.
	if _, err := legacy.Exec(ctx, `SELECT pg_advisory_lock(hashtext('gowave-test-legacy-listener'))`); err != nil {
		t.Fatal(err)
	}
	var schema string
	if err := legacy.QueryRow(ctx, `SELECT current_schema()`).Scan(&schema); err != nil {
		t.Fatal(err)
	}
	start := func(db *gorm.DB) (<-chan replicaCacheChange, func()) {
		t.Helper()
		conn, err := pgx.Connect(ctx, dialect.DSN)
		if err != nil {
			t.Fatal(err)
		}
		listener, stop := context.WithCancel(ctx)
		events := make(chan replicaCacheChange, 16)
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer conn.Close(context.Background())
			_ = listenReplicaCaches(listener, conn, database.PostgresCacheOrigin(db), func(change replicaCacheChange) {
				select {
				case events <- change:
				case <-listener.Done():
				}
			})
		}()
		cleanup := func() { stop(); <-done }
		t.Cleanup(cleanup)
		return events, cleanup
	}
	next := func(events <-chan replicaCacheChange, want string) {
		t.Helper()
		select {
		case change := <-events:
			if change.Scope != want || (want == "user-ids" && !slices.Equal(change.IDs, []uint64{user.ID})) {
				t.Fatalf("want %q for user %d, received %+v", want, user.ID, change)
			}
		case <-ctx.Done():
			t.Fatalf("no %q notification: %v", want, ctx.Err())
		}
	}
	update := func(db *gorm.DB, value string) {
		t.Helper()
		if err := db.Model(&user).Update("description", value).Error; err != nil {
			t.Fatal(err)
		}
	}
	marker := func() {
		t.Helper()
		if err := writer.Exec(`SELECT pg_notify('gowave_cache', json_build_object('schema', current_schema(), 'scope', 'marker')::text)`).Error; err != nil {
			t.Fatal(err)
		}
	}

	first, _ := start(writer)
	next(first, "all")
	update(writer, "solo local write")
	marker()
	next(first, "marker")
	update(replica, "write from a process without its own listener")
	next(first, "user-ids")

	tx := writer.WithContext(ctx).Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	defer tx.Rollback()
	update(tx, "written before the replica joined")
	second, stopSecond := start(replica)
	for {
		var waiting bool
		err := writer.Raw(`SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory'
			AND classid = hashtext('gowave-cache-ready')::oid AND objid = hashtext(current_schema())::oid
			AND NOT granted)`).Scan(&waiting).Error
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		select {
		case event := <-second:
			t.Fatalf("replica became ready before the in-flight write committed: %+v", event)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err := tx.Commit().Error; err != nil {
		t.Fatal(err)
	}
	next(second, "all")
	update(writer, "two listeners")
	next(second, "user-ids")
	next(first, "user-ids")
	stopSecond()
	// Closing the client socket can precede its removal from pg_stat_activity.
	for {
		present, err := database.HasPostgresReplica(ctx, writer)
		if err != nil {
			t.Fatal(err)
		}
		if !present {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("second listener still visible after disconnect", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	update(writer, "back to one listener")
	marker()
	next(first, "marker")

	if _, err := legacy.Exec(ctx, `LISTEN gowave_cache`); err != nil {
		t.Fatal(err)
	}
	// Other packages use the same PostgreSQL database with separate schemas.
	if err := writer.Exec(`SELECT pg_notify('gowave_cache', json_build_object('schema', current_schema() || '_other', 'scope', 'subscription')::text)`).Error; err != nil {
		t.Fatal(err)
	}
	update(writer, "legacy replica joined")
	next(first, "user-ids")
	for {
		notification, err := legacy.WaitForNotification(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var change replicaCacheChange
		if err := json.Unmarshal([]byte(notification.Payload), &change); err != nil {
			t.Fatal(err)
		}
		if change.Schema != schema {
			continue
		}
		if change.Scope != "user-ids" || !slices.Equal(change.IDs, []uint64{user.ID}) {
			t.Fatalf("unexpected legacy replica notification: %+v", change)
		}
		break
	}
}

func TestPostgresLargeBulkUpdateCollapsesToAllUsersNotification(t *testing.T) {
	writer := testdb.Open(t)
	dialect, ok := writer.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL notifications")
	}
	replica, err := database.Init("postgres", dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	pool, _ := replica.DB()
	defer pool.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())

	events := make(chan replicaCacheChange, 32)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = listenReplicaCaches(ctx, conn, database.PostgresCacheOrigin(replica), func(change replicaCacheChange) {
			select {
			case events <- change:
			case <-ctx.Done():
			}
		})
	}()
	defer func() { cancel(); <-done }()

	select {
	case first := <-events:
		if first.Scope != "all" {
			t.Fatalf("expected initial all, got %+v", first)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	// >1000 affected rows must collapse into a single all-users notification.
	if err := writer.Exec(`INSERT INTO users (short_uuid, username)
		SELECT 'bulk_' || i, 'bulk_' || i FROM generate_series(1, 1205) AS i`).Error; err != nil {
		t.Fatal(err)
	}
	if err := writer.Exec(`SELECT pg_notify('gowave_cache', json_build_object('schema', current_schema(), 'scope', 'marker')::text)`).Error; err != nil {
		t.Fatal(err)
	}
	var got []string
	for len(got) < 2 {
		select {
		case ev := <-events:
			got = append(got, ev.Scope)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for collapsed notify, received %v", got)
		}
	}
	if !slices.Equal(got, []string{"all-users", "marker"}) {
		t.Fatalf("got scopes %v, want [all-users marker]", got)
	}
}

func TestPostgresCrossRoleReplicaDiscoveryAndNoFalsePositive(t *testing.T) {
	adminDB := testdb.Open(t)
	dialect, ok := adminDB.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL")
	}
	var schema string
	if err := adminDB.Raw(`SELECT current_schema()`).Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	roleA := "gw_ra_" + strings.TrimPrefix(schema, "test_")
	roleB := "gw_rb_" + strings.TrimPrefix(schema, "test_")
	if err := adminDB.Exec(fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD 'pw' NOSUPERUSER`, roleA)).Error; err != nil {
		t.Skipf("test role cannot CREATE ROLE: %v", err)
	}
	t.Cleanup(func() {
		_ = adminDB.Exec(fmt.Sprintf(`DROP OWNED BY %s CASCADE`, roleA)).Error
		_ = adminDB.Exec(fmt.Sprintf(`DROP ROLE IF EXISTS %s`, roleA)).Error
	})
	if err := adminDB.Exec(fmt.Sprintf(`CREATE ROLE %s LOGIN PASSWORD 'pw' NOSUPERUSER`, roleB)).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = adminDB.Exec(fmt.Sprintf(`DROP OWNED BY %s CASCADE`, roleB)).Error
		_ = adminDB.Exec(fmt.Sprintf(`DROP ROLE IF EXISTS %s`, roleB)).Error
	})
	for _, r := range []string{roleA, roleB} {
		for _, stmt := range []string{
			fmt.Sprintf(`GRANT USAGE, CREATE ON SCHEMA %s TO %s`, schema, r),
			fmt.Sprintf(`GRANT ALL ON ALL TABLES IN SCHEMA %s TO %s`, schema, r),
			fmt.Sprintf(`GRANT ALL ON ALL SEQUENCES IN SCHEMA %s TO %s`, schema, r),
			fmt.Sprintf(`GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA %s TO %s`, schema, r),
		} {
			if err := adminDB.Exec(stmt).Error; err != nil {
				t.Fatal(err)
			}
		}
	}

	dsnFor := func(user string) string {
		u, err := url.Parse(dialect.DSN)
		if err != nil {
			t.Fatal(err)
		}
		u.User = url.UserPassword(user, "pw")
		return u.String()
	}
	dbA, err := database.Init("postgres", dsnFor(roleA))
	if err != nil {
		t.Fatal(err)
	}
	sqlA, _ := dbA.DB()
	defer sqlA.Close()
	dbB, err := database.Init("postgres", dsnFor(roleB))
	if err != nil {
		t.Fatal(err)
	}
	sqlB, _ := dbB.DB()
	defer sqlB.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	// Start listener for role A.
	connA, err := pgx.Connect(ctx, dsnFor(roleA))
	if err != nil {
		t.Fatal(err)
	}
	defer connA.Close(context.Background())
	readyA := make(chan struct{}, 1)
	doneA := make(chan struct{})
	errA := make(chan error, 1)
	go func() {
		defer close(doneA)
		errA <- listenReplicaCaches(ctx, connA, database.PostgresCacheOrigin(dbA), func(change replicaCacheChange) {
			if change.Scope == "all" {
				select {
				case readyA <- struct{}{}:
				default:
				}
			}
		})
	}()
	defer func() { cancel(); <-doneA }()
	select {
	case <-readyA:
	case <-doneA:
		t.Fatalf("role A listener exited before ready: %v", <-errA)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for role A listener readiness: %v", ctx.Err())
	}

	// Plain non-replica session under role B (like pg_dump/exporter) must NOT trigger HasPostgresReplica.
	exporter, err := pgx.Connect(ctx, dsnFor(roleB))
	if err != nil {
		t.Fatal(err)
	}
	defer exporter.Close(context.Background())
	has, err := database.HasPostgresReplica(ctx, dbA)
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Fatal("plain cross-role session falsely triggered HasPostgresReplica")
	}

	// Real replica listener under role B MUST be discovered by role A even though backend_type is NULL.
	connB, err := pgx.Connect(ctx, dsnFor(roleB))
	if err != nil {
		t.Fatal(err)
	}
	defer connB.Close(context.Background())
	eventsB := make(chan replicaCacheChange, 8)
	doneB := make(chan struct{})
	ctxB, cancelB := context.WithCancel(ctx)
	errB := make(chan error, 1)
	go func() {
		defer close(doneB)
		errB <- listenReplicaCaches(ctxB, connB, database.PostgresCacheOrigin(dbB), func(change replicaCacheChange) {
			select {
			case eventsB <- change:
			case <-ctxB.Done():
			}
		})
	}()
	defer func() { cancelB(); <-doneB }()
	select {
	case ev := <-eventsB:
		if ev.Scope != "all" {
			t.Fatalf("expected initial role B scope all, got %+v", ev)
		}
	case <-doneB:
		t.Fatalf("role B listener exited before ready: %v", <-errB)
	case <-ctx.Done():
		t.Fatalf("timed out waiting for role B listener readiness: %v", ctx.Err())
	}

	has, err = database.HasPostgresReplica(ctx, dbA)
	if err != nil {
		t.Fatal(err)
	}
	if !has {
		t.Fatal("role A failed to discover role B replica listener")
	}

	// Write via role A must notify role B.
	user := database.User{ShortUUID: "xrole", Username: "xrole", ExpireAt: time.Now().UTC().Add(time.Hour)}
	if err := dbA.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-eventsB:
		if ev.Scope != "user-ids" || !slices.Equal(ev.IDs, []uint64{user.ID}) {
			t.Fatalf("unexpected cross-role event: %+v", ev)
		}
	case <-ctx.Done():
		t.Fatal("role B did not receive cross-role user-ids notification")
	}
}

func TestOpenPostgresSessionAlignsDirectURLSchema(t *testing.T) {
	db := testdb.Open(t)
	dialect, ok := db.Dialector.(*postgres.Dialector)
	if !ok {
		t.Skip("requires PostgreSQL")
	}
	var poolSchema string
	if err := db.Raw(`SELECT current_schema()`).Scan(&poolSchema).Error; err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(dialect.DSN)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	q.Del("search_path")
	q.Del("options")
	parsed.RawQuery = q.Encode()
	database.SetDirectURL(db, parsed.String())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := database.OpenPostgresSession(ctx, db)
	if err != nil {
		t.Fatalf("OpenPostgresSession failed: %v", err)
	}
	defer conn.Close(context.Background())
	var connSchema string
	if err := conn.QueryRow(ctx, `SELECT current_schema()`).Scan(&connSchema); err != nil {
		t.Fatal(err)
	}
	if connSchema != poolSchema {
		t.Fatalf("direct session schema = %q, want %q", connSchema, poolSchema)
	}
}
