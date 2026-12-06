package database

import (
	"github.com/google/uuid"
	"os"
	"testing"
)

func TestMigrationsFreshAndExisting(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := ":memory:"
			if dialect == "postgres" {
				dsn = os.Getenv("GOWAVE_TEST_POSTGRES")
				if dsn == "" {
					t.Skip("GOWAVE_TEST_POSTGRES not set")
				}
			}
			db, err := Init(dialect, dsn)
			if err != nil {
				t.Fatal(err)
			}
			sql, _ := db.DB()
			defer sql.Close()
			if dialect == "postgres" {
				name := "test_" + uuid.New().String()[:8]
				if err := db.Exec("CREATE SCHEMA " + name).Error; err != nil {
					t.Fatal(err)
				}
				defer db.Exec("DROP SCHEMA " + name + " CASCADE")
				sql.SetMaxOpenConns(1)
				if err := db.Exec("SET search_path TO " + name).Error; err != nil {
					t.Fatal(err)
				}
			}
			// Simulate upstream settings and a native UUID parent table.
			settingsDDL := `CREATE TABLE remnawave_settings (id integer PRIMARY KEY,passkey_settings text,oauth2_settings text,password_settings text,branding_settings text)`
			if err := db.Exec(settingsDDL).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec(`INSERT INTO remnawave_settings VALUES (1,'{}','{}','{"enabled":false}','{}')`).Error; err != nil {
				t.Fatal(err)
			}
			if dialect == "postgres" {
				if err := db.Exec(`CREATE TABLE admin (uuid uuid PRIMARY KEY,username varchar(64),password_hash varchar(255),role varchar(32),created_at timestamptz,updated_at timestamptz)`).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := AutoMigrate(db); err != nil {
				t.Fatal(err)
			}
			host := Host{UUID: uuid.NewString(), Remark: "existing", Address: "example.com", Port: 443}
			if err := db.Create(&host).Error; err != nil {
				t.Fatal(err)
			}
			// Simulate a database from before host response-rule restrictions.
			if err := db.Exec("ALTER TABLE hosts DROP COLUMN include_in_srr_rules").Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Exec("DELETE FROM gowave_migrations WHERE name = ?", "009_host_srr_rules.sql").Error; err != nil {
				t.Fatal(err)
			}
			if err := AutoMigrate(db); err != nil {
				t.Fatal("host rule migration:", err)
			}
			if err := db.First(&host, "uuid = ?", host.UUID).Error; err != nil || host.Remark != "existing" || len(host.IncludeInSrrRules) != 0 {
				t.Fatalf("existing host changed: %+v (%v)", host, err)
			}
			for _, statement := range []string{
				"ALTER TABLE jobs DROP COLUMN user_id_from",
				"ALTER TABLE jobs DROP COLUMN user_id_through",
				"DELETE FROM gowave_migrations WHERE name = '012_job_user_ranges.sql'",
				"INSERT INTO jobs (id, kind, target, state, payload) VALUES ('old-job', 'user-sync-bulk', 'old-node', 'pending', '[]')",
			} {
				if err := db.Exec(statement).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := AutoMigrate(db); err != nil {
				t.Fatal("job ranges migration:", err)
			}
			var job Job
			if err := db.First(&job, "id = ?", "old-job").Error; err != nil || job.Target != "old-node" || job.State != "pending" ||
				job.Payload != "[]" || job.UserIDFrom != nil || job.UserIDThrough != nil {
				t.Fatalf("existing job changed: %+v (%v)", job, err)
			}
			if err := AutoMigrate(db); err != nil {
				t.Fatal("migration replay:", err)
			}
			var settings PanelSetting
			if err := db.First(&settings).Error; err != nil {
				t.Fatal(err)
			}
			if settings.PasswordSettings != `{"enabled":false}` || !settings.IsLoginAllowed {
				t.Fatalf("settings changed or not upgraded: %+v", settings)
			}
			if err := db.Create(&Admin{UUID: uuid.NewString(), Username: "test", PasswordHash: "preserved", Role: "ADMIN"}).Error; err != nil {
				t.Fatal(err)
			}
			var count int64
			db.Table("gowave_migrations").Count(&count)
			expected := int64(14)
			if dialect == "postgres" {
				expected = 17 // Cache notifications and tuning are PostgreSQL-only.
			}
			if count != expected {
				t.Fatalf("expected %d migrations, got %d", expected, count)
			}
		})
	}
}

func TestFreshSchema(t *testing.T) {
	db, err := Init("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	sql, _ := db.DB()
	defer sql.Close()
	if err := AutoMigrate(db); err != nil {
		t.Fatal(err)
	}
	if len(SchemaTableOrder()) != len(schemaModels()) {
		t.Fatal("restore table list differs from model list")
	}
}

func TestBrandingMigrationPreservesCustomTitles(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			dsn := ":memory:"
			if dialect == "postgres" {
				dsn = os.Getenv("GOWAVE_TEST_POSTGRES")
				if dsn == "" {
					t.Skip("GOWAVE_TEST_POSTGRES not set")
				}
			}
			db, err := Init(dialect, dsn)
			if err != nil {
				t.Fatal(err)
			}
			sql, _ := db.DB()
			defer sql.Close()
			if dialect == "postgres" {
				name := "branding_" + uuid.NewString()[:8]
				if err := db.Exec("CREATE SCHEMA " + name).Error; err != nil {
					t.Fatal(err)
				}
				defer db.Exec("DROP SCHEMA " + name + " CASCADE")
				sql.SetMaxOpenConns(1)
				if err := db.Exec("SET search_path TO " + name).Error; err != nil {
					t.Fatal(err)
				}
			}
			if err := AutoMigrate(db); err != nil {
				t.Fatal(err)
			}
			var fresh PanelSetting
			if err := db.First(&fresh).Error; err != nil {
				t.Fatal(err)
			}
			if fresh.Title != "Gowave" {
				t.Fatalf("fresh title %q", fresh.Title)
			}
			for _, title := range []string{"Remnawave", "GoWave", "Custom Company", "{cyan}My{white}Panel"} {
				if err := db.Model(&PanelSetting{}).Where("id = ?", fresh.ID).Update("title", title).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Exec("DELETE FROM gowave_migrations WHERE name IN (?, ?)", "005_gowave_branding.sql", "011_gowave_title.sql").Error; err != nil {
					t.Fatal(err)
				}
				if err := AutoMigrate(db); err != nil {
					t.Fatal(err)
				}
				var saved PanelSetting
				if err := db.First(&saved).Error; err != nil {
					t.Fatal(err)
				}
				want := title
				if title == "Remnawave" || title == "GoWave" {
					want = "Gowave"
				}
				if saved.Title != want {
					t.Fatalf("%q became %q; want %q", title, saved.Title, want)
				}
			}
		})
	}
}
