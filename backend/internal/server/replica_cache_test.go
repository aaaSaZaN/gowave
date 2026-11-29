package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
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
		done <- listenReplicaCaches(ctx, conn, func(change replicaCacheChange) {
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
