package server

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gowave/config"
	"gowave/internal/database"
	"gowave/internal/testdb"
	"gowave/internal/users"
)

func TestDatabaseDescriptionOmitsCredentials(t *testing.T) {
	path, err := filepath.Abs("demo.db")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ driver, dsn, want string }{
		{"sqlite", "file:demo.db?cache=shared", "SQLite " + path},
		{"postgres", "postgres://user:secret@example.org:5432/test?sslmode=require", "PostgreSQL example.org:5432/test"},
		{"postgres", "user=user password=secret dbname='test'", "PostgreSQL localhost/test"},
		{"postgres", "host=::1 port=5432 dbname=test", "PostgreSQL [::1]:5432/test"},
	} {
		if got := describeDatabase(&config.Config{DBDriver: tc.driver, DatabaseURL: tc.dsn}); got != tc.want {
			t.Errorf("database description: %q, want %q", got, tc.want)
		}
	}
}

func TestStartupSummary(t *testing.T) {
	db := testdb.Open(t)
	if countMigrations(db) == 0 {
		t.Fatal("missing applied migrations")
	}
	if err := db.Create(&database.Job{ID: "failed", State: "failed"}).Error; err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	old := slog.Default()
	defer slog.SetDefault(old)
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	cfg := &config.Config{MetricsEnabled: true, MetricsUser: "metrics", MetricsPort: "3001", PanelBasePath: "/dashboard/", MetricsPass: "private-value"}
	cfg.Notifications.TelegramEnabled = true
	cfg.Notifications.TelegramUsers = "private-value"
	cfg.Notifications.TelegramProxy = "private-value"
	cfg.Notifications.WebhookEnabled = true
	cfg.Notifications.WebhookURLs = []string{"private-value"}
	logStartupSummary(cfg, db, &App{StaticDir: t.TempDir()})
	text := output.String()
	for _, want := range []string{"/dashboard/", "with basic auth", "1 failed", "Node certificates are missing", "users through a proxy", "Webhooks on, 1 URL"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in summary: %s", want, text)
		}
	}
	if strings.Contains(text, "private-value") {
		t.Fatal("private configuration leaked into logs")
	}
}

func TestLeaderDrainsBeforeReturning(t *testing.T) {
	db := testdb.Open(t)
	if raw := os.Getenv("GOWAVE_TEST_POSTGRES"); raw != "" {
		database.SetDirectURL(db, raw)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	drained := make(chan struct{})
	runBackgroundLeader(ctx, db, func(worker context.Context) {
		cancel()
		<-worker.Done()
		close(drained)
	})
	select {
	case <-drained:
	default:
		t.Fatal("worker never started or still active")
	}
}

func TestCacheListenerFiltersOtherSchemas(t *testing.T) {
	db := testdb.Open(t)
	if db.Dialector.Name() != "postgres" {
		t.Skip("requires PostgreSQL notifications")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := database.OpenPostgresSession(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var changes []string
	err = listenReplicaCaches(ctx, conn, "test", func(change replicaCacheChange) {
		changes = append(changes, change.Scope)
		switch len(changes) {
		case 1:
			for _, schema := range []string{"other", change.Schema} {
				if err := db.Exec("SELECT pg_notify('gowave_cache', ?)", `{"schema":"`+schema+`","scope":"auth"}`).Error; err != nil {
					t.Fatal(err)
				}
			}
		case 2:
			if change.Schema == "other" {
				t.Error("accepted a different schema")
			}
			cancel()
		}
	})
	if !errors.Is(err, context.Canceled) || strings.Join(changes, ",") != "all,auth,all" {
		t.Fatalf("invalidations: %v, %v", changes, err)
	}
}

func TestAppProcessesPendingWorkOnlyAfterStart(t *testing.T) {
	db := testdb.Open(t)
	app := NewApp(&config.Config{AppSecret: strings.Repeat("x", 32), JWTLifetime: 12, JobWorkers: 1}, db)
	user := database.User{Username: "pending", ShortUUID: "pending", Status: "DISABLED"}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := users.NewService(db).EnqueueBulkDeleteByStatus("DISABLED"); err != nil {
		t.Fatal(err)
	}
	var job database.Job
	if err := db.First(&job, "kind = ?", users.BulkJobKind).Error; err != nil || job.State != "pending" {
		t.Fatalf("before start: %s %v", job.State, err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	app.Start(ctx)
	defer func() { cancel(); app.wait(5 * time.Second) }()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for job.State != "completed" {
		select {
		case <-ctx.Done():
			t.Fatalf("job did not finish: %s %s", job.State, job.LastError)
		case <-ticker.C:
			if err := db.First(&job, "id = ?", job.ID).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	var count int64
	if err := db.Model(&database.User{}).Where("id=?", user.ID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("deleted users still present: %d %v", count, err)
	}
}
