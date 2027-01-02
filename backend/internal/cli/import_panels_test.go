package cli

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gowave/internal/database"
	"gowave/internal/testdb"
)

func sourceFixture(t *testing.T, statements ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "source.db")
	db, err := gorm.Open(sqlite.Open(path), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range statements {
		if err := db.Exec(s).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestPasarGuardImportRemapsAndReimports(t *testing.T) {
	src := sourceFixture(t,
		`CREATE TABLE users (id INTEGER,username TEXT,status TEXT,used_traffic INTEGER,data_limit INTEGER,proxy_settings TEXT)`,
		`INSERT INTO users VALUES(1,'imported','disabled',123,0,'{"vless":{"id":"a4dd626c-d4ac-4833-97b8-ff4b9caadbef"}}')`,
		`CREATE TABLE user_hwids(user_id INTEGER,hwid TEXT)`,
		`INSERT INTO user_hwids VALUES(1,'shared')`)
	dst := testdb.Open(t)
	unrelated := database.User{Username: "unrelated", ShortUUID: "unrelated"}
	if err := dst.Create(&unrelated).Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ImportFromPasarGuard(dst, src); err != nil {
			t.Fatal(err)
		}
	}
	var u database.User
	if err := dst.First(&u, "username = ?", "imported").Error; err != nil {
		t.Fatal(err)
	}
	if u.ID == unrelated.ID || u.Status != "DISABLED" || u.TrafficLimitBytes != 0 {
		t.Fatalf("bad mapped user: id=%d status=%s", u.ID, u.Status)
	}
	var d database.HwidDevice
	if err := dst.First(&d, "hwid = ?", "shared").Error; err != nil {
		t.Fatal(err)
	}
	if d.UserID != u.ID {
		t.Fatal("device points at unrelated user")
	}
	var traffic database.UserTraffic
	if err := dst.First(&traffic, "id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if traffic.UsedTrafficBytes != 123 {
		t.Fatal("traffic not imported")
	}
}
func Test3xUIImportAndRollback(t *testing.T) {
	src := sourceFixture(t,
		`CREATE TABLE inbounds (id INTEGER,protocol TEXT,settings TEXT,stream_settings TEXT,tag TEXT,port INTEGER,enable BOOLEAN)`,
		`INSERT INTO inbounds VALUES(1,'vless','{"clients":[{"id":"a4dd626c-d4ac-4833-97b8-ff4b9caadbef","email":"client","enable":true,"totalGB":1000,"subId":"old-link","tgId":"1234"},{"id":"8cc5f80f-6e26-4e60-b4b9-81f8b018a326","email":"second","enable":true,"subId":"old-link","tgId":""}]}','{"network":"tcp","security":"reality"}','test',443,1)`,
		`CREATE TABLE client_traffics(inbound_id INTEGER,email TEXT,up INTEGER,down INTEGER,all_time INTEGER,last_online INTEGER)`,
		`INSERT INTO client_traffics VALUES(1,'client',10,20,45,0)`)
	dst := testdb.Open(t)
	for range 2 {
		if err := ImportFrom3xUI(dst, src); err != nil {
			t.Fatal(err)
		}
	}
	var u database.User
	if err := dst.First(&u, "username = ?", "client").Error; err != nil {
		t.Fatal(err)
	}
	if u.ShortUUID != "old-link" || u.TrafficLimitBytes != 1000 || u.TelegramID == nil || *u.TelegramID != 1234 {
		t.Fatal("client fields lost")
	}
	var traffic database.UserTraffic
	if err := dst.First(&traffic, "id = ?", u.ID).Error; err != nil {
		t.Fatal(err)
	}
	if traffic.UsedTrafficBytes != 30 || traffic.LifetimeUsedTrafficBytes != 45 {
		t.Fatal("traffic lost")
	}
	bad := sourceFixture(t, `CREATE TABLE inbounds(id INTEGER,protocol TEXT,settings TEXT,tag TEXT)`, `INSERT INTO inbounds VALUES(2,'vmess','{}','unsupported')`)
	if err := ImportFrom3xUI(dst, bad); err == nil {
		t.Fatal("unsupported protocol must fail")
	}
	var second database.User
	if err := dst.First(&second, "username = ?", "second").Error; err != nil {
		t.Fatal(err)
	}
	if second.ShortUUID == "old-link" || second.TelegramID != nil {
		t.Fatal("shared subscription or empty telegram ID incorrectly mapped")
	}
	var count int64
	dst.Model(&database.User{}).Count(&count)
	if count != 2 {
		t.Fatal("unexpected writes after failed import")
	}
}

// Opt-in local verification; production data never becomes a fixture.
func TestPasarGuardProductionBackup(t *testing.T) {
	source := os.Getenv("GOWAVE_TEST_PASARGUARD_BACKUP")
	if source == "" {
		t.Skip("set GOWAVE_TEST_PASARGUARD_BACKUP to verify a private backup")
	}
	dst := testdb.Open(t)
	for range 2 {
		if err := ImportFromPasarGuard(dst, source); err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"users", "hwid_user_devices", "nodes", "hosts", "config_profiles", "nodes_usage_history", "nodes_user_usage_history", "user_subscription_request_history"} {
		var count int64
		if err := dst.Table(table).Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d", table, count)
	}
}

func TestPasarGuardImportRollback(t *testing.T) {
	src := sourceFixture(t,
		`CREATE TABLE users(id INTEGER,username TEXT,proxy_settings TEXT)`,
		`INSERT INTO users VALUES(1,'valid','{}'),(2,'invalid','broken')`)
	dst := testdb.Open(t)
	if err := ImportFromPasarGuard(dst, src); err == nil {
		t.Fatal("malformed settings accepted")
	}
	var count int64
	if err := dst.Model(&database.User{}).Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("failed import retained earlier users")
	}
}

func TestPasarGuardTopologyAndUsage(t *testing.T) {
	src := sourceFixture(t,
		`CREATE TABLE users (id INTEGER,username TEXT,status TEXT,used_traffic INTEGER,data_limit INTEGER,proxy_settings TEXT)`,
		`INSERT INTO users VALUES(17,'customer','active',50,1000,'{}')`,
		`CREATE TABLE core_configs(id INTEGER,name TEXT,type TEXT,config TEXT)`,
		`INSERT INTO core_configs VALUES(3,'main','xray','{"inbounds":[{"protocol":"vless","tag":"external","port":443}]}')`,
		`CREATE TABLE nodes(id INTEGER,name TEXT,address TEXT,port INTEGER,core_config_id INTEGER,uplink INTEGER,downlink INTEGER,usage_coefficient REAL)`,
		`INSERT INTO nodes VALUES(9,'Edge','edge.test',443,3,200,300,1.5)`,
		`CREATE TABLE groups(id INTEGER,name TEXT)`, `INSERT INTO groups VALUES(4,'team')`,
		`CREATE TABLE users_groups_association(user_id INTEGER,groups_id INTEGER)`, `INSERT INTO users_groups_association VALUES(17,4)`,
		`CREATE TABLE inbounds(id INTEGER,tag TEXT)`, `INSERT INTO inbounds VALUES(8,'external')`,
		`CREATE TABLE inbounds_groups_association(inbound_id INTEGER,group_id INTEGER)`, `INSERT INTO inbounds_groups_association VALUES(8,4)`,
		`CREATE TABLE hosts(id INTEGER,remark TEXT,address TEXT,port INTEGER,inbound_tag TEXT,security TEXT)`,
		`INSERT INTO hosts VALUES(8,'public','edge.test',443,'external','inbound_default')`,
		`CREATE TABLE node_usages(node_id INTEGER,created_at DATETIME,uplink INTEGER,downlink INTEGER)`,
		`INSERT INTO node_usages VALUES(9,'2026-01-01',12,34),(99,'2026-01-01',1,1)`,
		`CREATE TABLE node_user_usages(node_id INTEGER,user_id INTEGER,created_at DATETIME,used_traffic INTEGER)`,
		`INSERT INTO node_user_usages VALUES(9,17,'2026-01-01',46)`,
		`CREATE TABLE user_usage_logs(user_id INTEGER,used_traffic_at_reset INTEGER,reset_at DATETIME)`,
		`INSERT INTO user_usage_logs VALUES(17,20,'2025-12-01')`,
		`CREATE TABLE user_subscription_updates(user_id INTEGER,created_at DATETIME,user_agent TEXT,ip TEXT)`,
		`INSERT INTO user_subscription_updates VALUES(17,'2026-01-01','test','192.0.2.1')`)
	db := testdb.Open(t)
	for range 2 {
		if err := ImportFromPasarGuard(db, src); err != nil {
			t.Fatal(err)
		}
	}
	var node database.Node
	if err := db.First(&node, "name = ?", "Edge").Error; err != nil {
		t.Fatal(err)
	}
	if !node.IsDisabled || node.ActiveConfigProfileUUID == nil || node.TrafficUsedBytes != 500 || node.ConsumptionMultiplier != 1500000000 {
		t.Fatalf("invalid imported node: %+v", node)
	}
	var host database.Host
	if err := db.First(&host, "remark = ?", "public").Error; err != nil {
		t.Fatal(err)
	}
	if host.SecurityLayer != "DEFAULT" || host.ConfigProfileUUID == nil || *host.ConfigProfileUUID != *node.ActiveConfigProfileUUID || host.ConfigProfileInboundUUID == nil {
		t.Fatal("host lost profile association")
	}
	var user database.User
	if err := db.Preload("Traffic").First(&user, "username = ?", "customer").Error; err != nil {
		t.Fatal(err)
	}
	if user.LastTrafficResetAt == nil || user.Traffic == nil || user.Traffic.LifetimeUsedTrafficBytes != 70 {
		t.Fatalf("reset history: %+v", user.Traffic)
	}
	var links int64
	if err := db.Table("internal_squad_members m").Joins("JOIN internal_squad_inbounds i ON i.internal_squad_uuid=m.internal_squad_uuid").Where("m.user_id=? AND i.inbound_uuid=?", user.ID, *host.ConfigProfileInboundUUID).Count(&links).Error; err != nil || links != 1 {
		t.Fatalf("squad to inbound links: %d, %v", links, err)
	}
	for _, table := range []string{"nodes_usage_history", "nodes_user_usage_history", "user_subscription_request_history"} {
		var count int64
		if err := db.Table(table).Count(&count).Error; err != nil || count != 1 {
			t.Errorf("%s count: %d, %v", table, count, err)
		}
	}
}

func TestPasarGuardZIPRequiresRootDatabase(t *testing.T) {
	db := testdb.Open(t)
	source := sourceFixture(t, `CREATE TABLE users (id INTEGER,username TEXT,status TEXT,proxy_settings TEXT)`, `INSERT INTO users VALUES(42,'archived','active','{}')`)
	for _, name := range []string{"sub/db.sqlite3", "db.sqlite3"} {
		path := filepath.Join(t.TempDir(), "backup.zip")
		file, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		writer := zip.NewWriter(file)
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		src, err := os.Open(source)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.Copy(entry, src); err != nil {
			t.Fatal(err)
		}
		if err := src.Close(); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		err = ImportFromPasarGuard(db, path)
		if (err == nil) != (name == "db.sqlite3") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var user database.User
	if err := db.First(&user, "username=?", "archived").Error; err != nil {
		t.Fatal(err)
	}
}

func TestImport3xUIExpiryAndCredentialConflicts(t *testing.T) {
	db := testdb.Open(t)
	fixture := func(password string) string {
		return sourceFixture(t,
			`CREATE TABLE inbounds(id INTEGER,protocol TEXT,settings TEXT,tag TEXT,port INTEGER,enable BOOLEAN)`,
			`INSERT INTO inbounds VALUES(1,'trojan','{"clients":[{"email":"past","enable":true,"password":"`+password+`","reset":7,"expiryTime":1609459200000,"created_at":1577836800000}]}','one',443,1)`,
			`INSERT INTO inbounds VALUES(2,'shadowsocks','{"clients":[{"email":"off","enable":true,"password":"key","reset":30}]}','two',444,0)`)
	}
	if err := ImportFrom3xUI(db, fixture("first")); err != nil {
		t.Fatal(err)
	}
	if err := ImportFrom3xUI(db, fixture("different")); err == nil {
		t.Fatal("accepted conflicting credentials")
	}
	var past, off database.User
	if err := db.First(&past, "username=?", "past").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.First(&off, "username=?", "off").Error; err != nil {
		t.Fatal(err)
	}
	if past.Status != "EXPIRED" || past.TrojanPassword != "first" || past.TrafficLimitStrategy != "WEEK" || past.CreatedAt.Year() != 2020 {
		t.Fatal("incorrect expired account")
	}
	if off.Status != "DISABLED" || off.SsPassword != "key" || off.TrafficLimitStrategy != "MONTH" {
		t.Fatal("incorrect disabled account")
	}
}
