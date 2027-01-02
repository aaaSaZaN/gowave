package cli

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gowave/config"
	"gowave/internal/auth"
	"gowave/internal/database"
	"gowave/internal/testdb"

	"gorm.io/gorm"
)

func seedCleanupTables(t *testing.T, db *gorm.DB) (database.User, database.Node) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Second)

	user := database.User{
		ShortUUID:            "cleanupshort0001",
		Username:             "cleanup_user",
		Status:               "ACTIVE",
		TrafficLimitStrategy: "NO_RESET",
		ExpireAt:             now.Add(24 * time.Hour),
		VlessUUID:            "11111111-1111-4111-8111-111111111111",
		TrojanPassword:       "trojanpass123456",
		SsPassword:           "sspass1234567890",
		CreatedAt:            now,
		UpdatedAt:            now,
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}

	node := database.Node{
		UUID:      "22222222-2222-4222-8222-222222222222",
		Name:      "cleanup-node",
		Address:   "192.0.2.10",
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := db.Create(&node).Error; err != nil {
		t.Fatalf("create node: %v", err)
	}

	ios, android := "iOS", "Android"
	devices := []database.HwidDevice{
		{HWID: "dev-1", UserID: user.ID, Platform: &ios, CreatedAt: now, UpdatedAt: now},
		{HWID: "dev-2", UserID: user.ID, Platform: &android, CreatedAt: now, UpdatedAt: now},
	}
	if err := db.Create(&devices).Error; err != nil {
		t.Fatalf("create hwid devices: %v", err)
	}

	srh := []database.UserSubscriptionRequestHistory{
		{UserID: user.ID, SrrResponseType: "XRAY_BASE64", RequestAt: now},
		{UserID: user.ID, SrrResponseType: "SINGBOX", RequestAt: now.Add(time.Minute)},
	}
	if err := db.Create(&srh).Error; err != nil {
		t.Fatalf("create srh: %v", err)
	}

	usage := []database.NodesUserUsageHistory{
		{NodeID: node.ID, UserID: user.ID, TotalBytes: 1024, CreatedAt: now, UpdatedAt: now},
		{NodeID: node.ID, UserID: user.ID, TotalBytes: 2048, CreatedAt: now.Add(time.Hour), UpdatedAt: now.Add(time.Hour)},
	}
	if err := db.Create(&usage).Error; err != nil {
		t.Fatalf("create usage: %v", err)
	}

	return user, node
}

func tableCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func TestTruncateCleanupCommands(t *testing.T) {
	db := testdb.Open(t)
	user, _ := seedCleanupTables(t, db)

	removed, err := TruncateHwidDevices(db)
	if err != nil {
		t.Fatalf("TruncateHwidDevices: %v", err)
	}
	if removed != 2 {
		t.Fatalf("TruncateHwidDevices removed = %d, want 2", removed)
	}
	if got := tableCount(t, db, "hwid_user_devices"); got != 0 {
		t.Fatalf("hwid_user_devices count = %d, want 0", got)
	}
	if got := tableCount(t, db, "user_subscription_request_history"); got != 2 {
		t.Fatalf("srh count changed to %d, want 2", got)
	}
	if got := tableCount(t, db, "nodes_user_usage_history"); got != 2 {
		t.Fatalf("usage count changed to %d, want 2", got)
	}

	removed, err = TruncateSubscriptionRequestHistory(db)
	if err != nil {
		t.Fatalf("TruncateSubscriptionRequestHistory: %v", err)
	}
	if removed != 2 {
		t.Fatalf("TruncateSubscriptionRequestHistory removed = %d, want 2", removed)
	}
	if got := tableCount(t, db, "user_subscription_request_history"); got != 0 {
		t.Fatalf("srh count = %d, want 0", got)
	}
	fresh := database.UserSubscriptionRequestHistory{
		UserID:          user.ID,
		SrrResponseType: "RAW",
		RequestAt:       time.Now().UTC(),
	}
	if err := db.Create(&fresh).Error; err != nil {
		t.Fatalf("insert fresh srh: %v", err)
	}
	if fresh.ID != 1 {
		t.Fatalf("fresh srh id after restart identity = %d, want 1", fresh.ID)
	}

	removed, err = TruncateUsersUsageHistory(db)
	if err != nil {
		t.Fatalf("TruncateUsersUsageHistory: %v", err)
	}
	if removed != 2 {
		t.Fatalf("TruncateUsersUsageHistory removed = %d, want 2", removed)
	}
	if got := tableCount(t, db, "nodes_user_usage_history"); got != 0 {
		t.Fatalf("nodes_user_usage_history count = %d, want 0", got)
	}

	// Users and nodes must remain untouched.
	if got := tableCount(t, db, "users"); got != 1 {
		t.Fatalf("users count = %d, want 1", got)
	}
	if got := tableCount(t, db, "nodes"); got != 1 {
		t.Fatalf("nodes count = %d, want 1", got)
	}

	// Idempotent on empty tables.
	if n, err := TruncateHwidDevices(db); err != nil || n != 0 {
		t.Fatalf("second TruncateHwidDevices = (%d, %v), want (0, nil)", n, err)
	}
	if n, err := TruncateUsersUsageHistory(db); err != nil || n != 0 {
		t.Fatalf("second TruncateUsersUsageHistory = (%d, %v), want (0, nil)", n, err)
	}
}

func TestConfirmAndTruncate(t *testing.T) {
	db := testdb.Open(t)
	seedCleanupTables(t, db)

	confirmAndTruncate(db, bufio.NewReader(strings.NewReader("n\n")), "HWID devices", "hwid_user_devices", TruncateHwidDevices)
	if got := tableCount(t, db, "hwid_user_devices"); got != 2 {
		t.Fatalf("aborted truncate modified table: count = %d, want 2", got)
	}

	confirmAndTruncate(db, bufio.NewReader(strings.NewReader("\n")), "HWID devices", "hwid_user_devices", TruncateHwidDevices)
	if got := tableCount(t, db, "hwid_user_devices"); got != 2 {
		t.Fatalf("default-no truncate modified table: count = %d, want 2", got)
	}

	confirmAndTruncate(db, bufio.NewReader(strings.NewReader("y\n")), "HWID devices", "hwid_user_devices", TruncateHwidDevices)
	if got := tableCount(t, db, "hwid_user_devices"); got != 0 {
		t.Fatalf("confirmed truncate did not clear table: count = %d, want 0", got)
	}
}

func TestRunRescueTruncateFlags(t *testing.T) {
	cases := []struct {
		flag  string
		table string
	}{
		{flag: "--truncate-hwid", table: "hwid_user_devices"},
		{flag: "--reset-hwid", table: "hwid_user_devices"},
		{flag: "--truncate-srh", table: "user_subscription_request_history"},
		{flag: "--truncate-users-usage", table: "nodes_user_usage_history"},
	}

	for _, tc := range cases {
		t.Run(tc.flag, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "rescue.db")
			db, err := database.Init("sqlite", dbPath)
			if err != nil {
				t.Fatalf("init sqlite: %v", err)
			}
			if err := database.AutoMigrate(db); err != nil {
				t.Fatalf("migrate sqlite: %v", err)
			}
			seedCleanupTables(t, db)

			cfg := &config.Config{DatabaseURL: dbPath, KeepRootDB: true}
			RunRescue(db, cfg, []string{tc.flag})

			verify, err := database.Init("sqlite", dbPath)
			if err != nil {
				t.Fatalf("reopen sqlite: %v", err)
			}
			t.Cleanup(func() {
				if sqlDB, err := verify.DB(); err == nil {
					_ = sqlDB.Close()
				}
			})

			if got := tableCount(t, verify, tc.table); got != 0 {
				t.Fatalf("%s left %d row(s) in %s, want 0", tc.flag, got, tc.table)
			}
			if got := tableCount(t, verify, "users"); got != 1 {
				t.Fatalf("%s altered users count = %d, want 1", tc.flag, got)
			}
		})
	}
}

func TestRescueAdminLifecycle(t *testing.T) {
	db := testdb.Open(t)
	cfg := &config.Config{AppSecret: strings.Repeat("x", 32)}
	input := func(s string) *bufio.Reader { return bufio.NewReader(strings.NewReader(s)) }
	checkCount := func(want int64) {
		t.Helper()
		var n int64
		if err := db.Model(&database.Admin{}).Count(&n).Error; err != nil || n != want {
			t.Fatalf("admins = %d, want %d: %v", n, want, err)
		}
	}
	resetAdminPasswordInteractive(db, cfg, input(""))
	createAdminInteractive(db, cfg, input("  \n"))
	createAdminInteractive(db, cfg, input("operator\nshort\n"))
	checkCount(0)
	createAdminInteractive(db, cfg, input(" operator \noriginal\n"))
	checkCount(1)
	verify := func(password string) {
		t.Helper()
		var admin database.Admin
		if err := db.First(&admin, "username = ?", "operator").Error; err != nil {
			t.Fatal(err)
		}
		if admin.Role != "ADMIN" || !auth.VerifyPassword(password, admin.PasswordHash, cfg.AppSecret) {
			t.Fatal("admin role or password does not match")
		}
	}
	resetAdminPasswordInteractive(db, cfg, input("unknown\nunused\n"))
	resetAdminPasswordInteractive(db, cfg, input("operator\nshort\n"))
	verify("original")
	resetAdminPasswordInteractive(db, cfg, input("operator\nchanged-password\n"))
	verify("changed-password")
	if err := db.Model(&database.PanelSetting{}).Where("id = 1").Update("password_auth_enabled", false).Error; err != nil {
		t.Fatal(err)
	}
	EnablePasswordAuth(db)
	var settings database.PanelSetting
	if err := db.First(&settings, 1).Error; err != nil || !settings.PasswordAuthEnabled {
		t.Fatalf("password login was not restored: %v", err)
	}
	ResetSuperadmin(db)
	checkCount(0)
}

func TestInteractiveRecoveryAndHelp(t *testing.T) {
	db := testdb.Open(t)
	cfg := &config.Config{KeepRootDB: true, AppSecret: strings.Repeat("x", 32)}
	in, err := os.CreateTemp(t.TempDir(), "input")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	// List an empty panel, create and list an admin, then decline cleanup.
	if _, err := io.WriteString(in, "4\n3\noperator\nprivate-test-value\n4\n5\n12\nno\n13\nno\n14\nno\ninvalid\n0\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	stdin, stdout := os.Stdin, os.Stdout
	defer func() { os.Stdin, os.Stdout = stdin, stdout }()
	os.Stdin, os.Stdout = in, out
	RunRescue(nil, cfg, []string{"--help"})
	interactiveMenu(db, cfg)
	data, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"--enable-password-auth", "--reset-admin", "No admins found", "Username: operator", "Invalid option", "Exiting Rescue CLI"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(string(data), "private-test-value") {
		t.Fatal("password printed in rescue output")
	}
}
