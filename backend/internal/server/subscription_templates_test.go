package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"gowave/internal/database"
)

func TestSubscriptionTemplateWritesWithoutJSON(t *testing.T) {
	e := newProbeEnv(t)
	if e.db.Dialector.Name() == "postgres" {
		// Reproduce a database where template_json was defined as JSON.
		if err := e.db.Exec(`ALTER TABLE subscription_templates ALTER COLUMN template_json
			TYPE json USING NULLIF(template_json, '')::json`).Error; err != nil {
			t.Fatal(err)
		}
		sqlDB, err := e.db.DB()
		if err != nil {
			t.Fatal(err)
		}
		// Drop connections with statements prepared during seeding against the text column.
		sqlDB.SetMaxIdleConns(0)
		sqlDB.SetMaxIdleConns(database.DefaultMaxConnections)
	}

	const path = "/api/subscription-templates"
	var existing database.SubscriptionTemplate
	if err := e.db.Where("template_type = ?", "MIHOMO").First(&existing).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Model(&existing).Update("template_json", nil).Error; err != nil {
		t.Fatal(err)
	}

	t.Run("rename existing YAML template", func(t *testing.T) {
		status, body := e.do(http.MethodPatch, path, map[string]string{
			"uuid": existing.UUID,
			"name": "Renamed Mihomo",
		})
		if status != http.StatusOK {
			t.Fatalf("PATCH returned %d: %s", status, body)
		}
		var count int64
		if err := e.db.Model(&database.SubscriptionTemplate{}).
			Where("uuid = ? AND name = ? AND template_json IS NULL", existing.UUID, "Renamed Mihomo").Count(&count).Error; err != nil {
			t.Fatal(err)
		}
		if count != 1 {
			t.Fatal("rename did not preserve the missing JSON")
		}
	})

	t.Run("create and edit YAML template", func(t *testing.T) {
		status, body := e.do(http.MethodPost, path, map[string]string{
			"name":         "Custom Mihomo",
			"templateType": "MIHOMO",
		})
		if status != http.StatusCreated {
			t.Fatalf("POST returned %d: %s", status, body)
		}
		var envelope struct {
			Response struct {
				UUID         string          `json:"uuid"`
				TemplateJSON json.RawMessage `json:"templateJson"`
			} `json:"response"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			t.Fatal(err)
		}
		if envelope.Response.UUID == "" || string(envelope.Response.TemplateJSON) != "null" {
			t.Fatalf("unexpected create response: %s", body)
		}

		const yaml = "mixed-port: 7890\n"
		status, body = e.do(http.MethodPatch, path, map[string]string{
			"uuid":                envelope.Response.UUID,
			"encodedTemplateYaml": base64.StdEncoding.EncodeToString([]byte(yaml)),
		})
		if status != http.StatusOK {
			t.Fatalf("PATCH returned %d: %s", status, body)
		}
		var stored database.SubscriptionTemplate
		if err := e.db.Where("uuid = ? AND template_json IS NULL", envelope.Response.UUID).First(&stored).Error; err != nil {
			t.Fatal(err)
		}
		if stored.TemplateYaml != yaml {
			t.Fatalf("stored YAML = %q, want %q", stored.TemplateYaml, yaml)
		}
	})
}
