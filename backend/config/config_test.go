package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAppHostDefaultsToLoopback(t *testing.T) {
	t.Setenv("APP_HOST", "")
	if cfg := Load(); cfg.AppHost != "127.0.0.1" || !cfg.IsLoopbackHost() {
		t.Fatalf("AppHost = %q, want 127.0.0.1", cfg.AppHost)
	}
}

func TestIsLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1": true,
		"::1":       true,
		"[::1]":     true,
		"localhost": true,
		"0.0.0.0":   false,
		"":          false,
		"10.0.0.5":  false,
	} {
		if got := (&Config{AppHost: host}).IsLoopbackHost(); got != want {
			t.Errorf("IsLoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestDBMaxConnections(t *testing.T) {
	t.Setenv("APP_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("DB_MAX_CONNECTIONS", "20")
	if cfg := Load(); cfg.DBMaxConnections != 20 || cfg.Validate() != nil {
		t.Fatalf("DB_MAX_CONNECTIONS=20: got %d, %v", cfg.DBMaxConnections, cfg.Validate())
	}
	for _, bad := range []string{"0", "-1", "501", "many"} {
		t.Setenv("DB_MAX_CONNECTIONS", bad)
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "DB_MAX_CONNECTIONS") {
			t.Errorf("DB_MAX_CONNECTIONS=%q should be rejected, got %v", bad, err)
		}
	}
}

func TestJobWorkers(t *testing.T) {
	t.Setenv("APP_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("JOB_WORKERS", "")
	if cfg := Load(); cfg.JobWorkers != 12 || cfg.Validate() != nil {
		t.Fatalf("default job workers = %d: %v", cfg.JobWorkers, cfg.Validate())
	}
	t.Setenv("JOB_WORKERS", "24")
	if cfg := Load(); cfg.JobWorkers != 24 || cfg.Validate() != nil {
		t.Fatalf("custom job workers = %d: %v", cfg.JobWorkers, cfg.Validate())
	}
	for _, value := range []string{"0", "257", "many"} {
		t.Setenv("JOB_WORKERS", value)
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "JOB_WORKERS") {
			t.Fatalf("JOB_WORKERS=%q was not rejected: %v", value, err)
		}
	}
}

func TestUsageHistoryRetentionDays(t *testing.T) {
	t.Setenv("APP_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("SERVICE_USAGE_HISTORY_RETENTION_DAYS", "")
	if cfg := Load(); cfg.Service.UsageHistoryRetentionDays != 14 || cfg.Validate() != nil {
		t.Fatalf("default retention days = %d: %v", cfg.Service.UsageHistoryRetentionDays, cfg.Validate())
	}
	t.Setenv("SERVICE_USAGE_HISTORY_RETENTION_DAYS", "31")
	if cfg := Load(); cfg.Service.UsageHistoryRetentionDays != 31 || cfg.Validate() != nil {
		t.Fatalf("custom retention days = %d: %v", cfg.Service.UsageHistoryRetentionDays, cfg.Validate())
	}
	t.Setenv("SERVICE_USAGE_HISTORY_RETENTION_DAYS", "0")
	if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "SERVICE_USAGE_HISTORY_RETENTION_DAYS") {
		t.Fatalf("invalid retention days were not rejected: %v", err)
	}
}

func TestUsagePollingConfiguration(t *testing.T) {
	t.Setenv("APP_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("NODE_STATS_POLL_INTERVAL", "")
	t.Setenv("USAGE_WRITERS", "")
	if cfg := Load(); cfg.NodeStatsPollInterval != 15*time.Second || cfg.UsageWriters != 4 || cfg.Validate() != nil {
		t.Fatalf("default usage polling: %s, %d: %v", cfg.NodeStatsPollInterval, cfg.UsageWriters, cfg.Validate())
	}
	t.Setenv("NODE_STATS_POLL_INTERVAL", "10s")
	t.Setenv("USAGE_WRITERS", "8")
	if cfg := Load(); cfg.NodeStatsPollInterval != 10*time.Second || cfg.UsageWriters != 8 || cfg.Validate() != nil {
		t.Fatalf("custom usage polling: %s, %d: %v", cfg.NodeStatsPollInterval, cfg.UsageWriters, cfg.Validate())
	}
	for key, value := range map[string]string{"NODE_STATS_POLL_INTERVAL": "31s", "USAGE_WRITERS": "0"} {
		t.Setenv(key, value)
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), key) {
			t.Fatalf("%s=%q was not rejected: %v", key, value, err)
		}
	}
}

func TestMetricsEnabled(t *testing.T) {
	for value, want := range map[string]bool{"": true, "true": true, "false": false, " FALSE ": false} {
		t.Setenv("METRICS_ENABLED", value)
		if got := Load().MetricsEnabled; got != want {
			t.Fatalf("METRICS_ENABLED=%q: got %v, want %v", value, got, want)
		}
	}
}

func TestSubUserCacheConfig(t *testing.T) {
	t.Setenv("APP_SECRET", "0123456789abcdef0123456789abcdef")

	// Defaults: size 10000, ttl 2d (48h)
	t.Setenv("SUB_USER_CACHE_SIZE", "")
	t.Setenv("SUB_USER_CACHE_TTL", "")
	cfg := Load()
	if cfg.SubUserCacheSize != 10000 {
		t.Fatalf("SubUserCacheSize default = %d, want 10000", cfg.SubUserCacheSize)
	}
	if cfg.SubUserCacheTTL != 5*time.Second {
		t.Fatalf("SubUserCacheTTL default = %v, want 5s", cfg.SubUserCacheTTL)
	}

	// Supports s, m, h, d
	cases := map[string]time.Duration{
		"2d":    48 * time.Hour,
		"1d":    24 * time.Hour,
		"3d":    72 * time.Hour,
		"0.5d":  12 * time.Hour,
		"12h":   12 * time.Hour,
		"30m":   30 * time.Minute,
		"15s":   15 * time.Second,
		"1d12h": 36 * time.Hour,
	}
	for raw, want := range cases {
		t.Setenv("SUB_USER_CACHE_TTL", raw)
		c := Load()
		if c.SubUserCacheTTL != want || c.Validate() != nil {
			t.Errorf("SUB_USER_CACHE_TTL=%q got %v (err: %v), want %v", raw, c.SubUserCacheTTL, c.Validate(), want)
		}
	}

	// Invalid durations
	for _, bad := range []string{"-1s", "0s", "invalid", "2weeks"} {
		t.Setenv("SUB_USER_CACHE_TTL", bad)
		if err := Load().Validate(); err == nil || !strings.Contains(err.Error(), "SUB_USER_CACHE_TTL") {
			t.Errorf("SUB_USER_CACHE_TTL=%q should be rejected, got %v", bad, err)
		}
	}
}

func TestDetectInstallDir(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("GOWAVE_INSTALL_DIR", tmp)
	if got := DetectInstallDir(); got != tmp {
		t.Fatalf("DetectInstallDir() = %q, want %q", got, tmp)
	}
}

func TestLoadFromInstallDir(t *testing.T) {
	tmp := t.TempDir()
	envContent := "APP_PORT=3999\nAPP_SECRET=0123456789abcdef0123456789abcdef\n"
	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte(envContent), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWAVE_INSTALL_DIR", tmp)
	cfg := Load()
	if cfg.AppPort != "3999" {
		t.Fatalf("cfg.AppPort = %q, want 3999", cfg.AppPort)
	}
	if cfg.InstallDir != tmp {
		t.Fatalf("cfg.InstallDir = %q, want %q", cfg.InstallDir, tmp)
	}
}

func TestRelativeDatabaseURLResolvesToInstallDir(t *testing.T) {
	tmp := t.TempDir()
	dbFile := filepath.Join(tmp, "gowave.db")
	if err := os.WriteFile(dbFile, []byte(""), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOWAVE_INSTALL_DIR", tmp)
	t.Setenv("DATABASE_URL", "gowave.db")
	t.Setenv("DB_DRIVER", "sqlite")
	cfg := Load()
	if cfg.DatabaseURL != dbFile {
		t.Fatalf("cfg.DatabaseURL = %q, want %q", cfg.DatabaseURL, dbFile)
	}
}

func TestDatabaseDirectURLLoadedAndTrimmed(t *testing.T) {
	t.Setenv("DB_DRIVER", "postgres")
	t.Setenv("DATABASE_URL", "postgres://gowave:pw@127.0.0.1:6432/gowave?sslmode=disable")
	t.Setenv("DATABASE_DIRECT_URL", "  postgres://gowave:pw@127.0.0.1:5432/gowave?sslmode=disable  ")
	cfg := Load()
	want := "postgres://gowave:pw@127.0.0.1:5432/gowave?sslmode=disable"
	if cfg.DatabaseDirectURL != want {
		t.Fatalf("cfg.DatabaseDirectURL = %q, want %q", cfg.DatabaseDirectURL, want)
	}
}
