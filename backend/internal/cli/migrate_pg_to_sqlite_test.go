package cli

import (
	"bufio"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"gowave/config"
	"gowave/internal/database"
)

func TestMigrationDestination(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{InstallDir: dir}
	for _, tc := range []struct{ arg, want string }{
		{" ", filepath.Join(dir, "gowave-migrated.sqlite")},
		{" copy.db ", filepath.Join(dir, "copy.db")},
		{"/tmp/absolute.sqlite", "/tmp/absolute.sqlite"},
	} {
		if got := migrationDestination(cfg, []string{"source", tc.arg}, 1); got != tc.want {
			t.Errorf("destination %q, want %q", got, tc.want)
		}
	}
}

func TestMigratePostgresToSQLite(t *testing.T) {
	raw := os.Getenv("GOWAVE_TEST_POSTGRES")
	if raw == "" {
		t.Skip("requires PostgreSQL")
	}
	// The importer reads public explicitly, so a separate schema is insufficient.
	admin, err := database.Init("postgres", raw)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGormDB(admin)
	var allowed bool
	if err := admin.Raw("SELECT rolcreatedb OR rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&allowed).Error; err != nil {
		t.Fatal(err)
	}
	if !allowed {
		t.Skip("requires permission to create an isolated database")
	}
	name := "gowave_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if err := admin.Exec("CREATE DATABASE " + name).Error; err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := admin.Exec("DROP DATABASE " + name).Error; err != nil {
			t.Error(err)
		}
	}()
	dsn, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	dsn.Path = "/" + name
	dsn.RawPath = ""
	query := dsn.Query()
	query.Del("dbname")
	query.Set("search_path", "public")
	dsn.RawQuery = query.Encode()
	source, err := database.Init("postgres", dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	defer closeGormDB(source)
	var current string
	if err := source.Raw("SELECT current_database()").Scan(&current).Error; err != nil || current != name {
		t.Fatalf("expected isolated database, got %q: %v", current, err)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "gowave-migrated.sqlite")
	if err := MigratePostgresToSQLite(nil, dsn.String(), dest); err == nil || !strings.Contains(err.Error(), "required upstream") {
		t.Fatalf("incomplete source: %v", err)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatalf("failed migration left files %v: %v", files, err)
	}
	applyUpstreamFixture(t, source)
	fixture := seedUpstreamSource(t, source)
	t.Chdir(dir)
	MigratePGToSQLiteInteractive(nil, bufio.NewReader(strings.NewReader(dsn.String()+"\n\n")))
	if _, err := os.Stat(dest); err != nil {
		t.Fatalf("default destination: %v", err)
	}
	if err := MigratePostgresToSQLite(nil, dsn.String(), dest); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("overwrite: %v", err)
	}
	target, err := database.Init("sqlite", dest)
	if err != nil {
		t.Fatal(err)
	}
	defer closeGormDB(target)
	for table, want := range fixture.counts {
		var count int64
		if err := target.Table(table).Count(&count).Error; err != nil || count != want {
			t.Errorf("%s: got %d, want %d: %v", table, count, want, err)
		}
	}
	var node database.Node
	if err := target.First(&node, "uuid = ?", fixture.nodeUUID).Error; err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(node.Tags, fixture.tags) {
		t.Errorf("tags = %v, want %v", node.Tags, fixture.tags)
	}
}

func TestDetectUpstreamEnvironmentPrecedence(t *testing.T) {
	// An installed panel takes precedence over fixtures in the working directory.
	if _, err := os.Stat("/opt/remnawave/.env"); !os.IsNotExist(err) {
		t.Skip("system panel configuration takes precedence")
	}
	root := t.TempDir()
	for _, dir := range []string{"test", "backend-ts"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(filepath.Join(root, "test"))
	set := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(value), 0600); err != nil {
			t.Fatal(err)
		}
	}
	set(".env", "DATABASE_URL=postgres://localhost/gowave\n")
	if _, err := DetectUpstreamPostgresDSN(); err == nil {
		t.Fatal("local Gowave database selected as upstream")
	}
	set(".env", "DATABASE_URL=postgres://remnawave-db:5432/source\n")
	if got, err := DetectUpstreamPostgresDSN(); err != nil || got != "postgres://127.0.0.1:6767/source" {
		t.Fatalf("container address: %s %v", got, err)
	}
	set("../backend-ts/.env", "# settings\nPOSTGRES_USER='test'\nPOSTGRES_PASSWORD='p@ss'\nPOSTGRES_DB=source\n")
	if got, err := DetectUpstreamPostgresDSN(); err != nil || got != "postgresql://test:p%40ss@127.0.0.1:6767/source?sslmode=disable" {
		t.Fatalf("settings: %s %v", got, err)
	}
	set("../backend-ts/.env", "DATABASE_URL=postgres://pool/source\nDIRECT_URL=postgres://direct/source\n")
	if got, err := DetectUpstreamPostgresDSN(); err != nil || got != "postgres://direct/source" {
		t.Fatalf("direct connection: %s %v", got, err)
	}
}

func TestInteractiveMigrationUsesConfiguredPostgresTarget(t *testing.T) {
	raw := os.Getenv("GOWAVE_TEST_POSTGRES")
	if raw == "" {
		t.Skip("requires PostgreSQL")
	}
	source, sourceDSN := openIsolatedPostgres(t, raw)
	applyUpstreamFixture(t, source)
	fixture := seedUpstreamSource(t, source)
	target, targetDSN := openIsolatedPostgres(t, raw)
	cfg := &config.Config{DBDriver: "postgres", DatabaseURL: targetDSN}
	t.Chdir(t.TempDir())
	MigratePGToPGInteractive(cfg, bufio.NewReader(strings.NewReader(sourceDSN+"\n\nn\n")))
	var count int64
	if err := target.Table("users").Count(&count).Error; err != nil || count != fixture.counts["users"] || count == 0 {
		t.Fatalf("configured target has %d users: %v", count, err)
	}
}
