package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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

func TestSubpageConfigFlowWithScopedAPIToken(t *testing.T) {
	e := newProbeEnv(t)
	if e.db.Dialector.Name() == "postgres" {
		// Match an upstream PostgreSQL database where config is jsonb.
		if err := e.db.Exec(`ALTER TABLE subscription_page_config
			ALTER COLUMN config DROP DEFAULT,
			ALTER COLUMN config TYPE jsonb USING config::jsonb,
			ALTER COLUMN config SET DEFAULT '{}'::jsonb`).Error; err != nil {
			t.Fatal(err)
		}
		sqlDB, err := e.db.DB()
		if err != nil {
			t.Fatal(err)
		}
		sqlDB.SetMaxIdleConns(0)
		sqlDB.SetMaxIdleConns(database.DefaultMaxConnections)
	}

	doWithToken := func(token, method, path string, body any) (int, []byte) {
		t.Helper()
		var reader io.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		}
		req, err := http.NewRequest(method, e.server.URL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, data
	}

	const defaultUUID = "00000000-0000-0000-0000-000000000000"

	// Match the scoped API token created for the upstream subscription-page container.
	subpageToken := e.mustCreate("/api/tokens", map[string]any{
		"name":          "subpage-reader",
		"expiresInDays": 30,
		"scopes": []string{
			"subscription-page-configs:list",
			"subscription-page-configs:get",
			"subscriptions:subpage-config",
			"system:metadata",
			"users:by-username",
		},
	}, "token")
	narrowToken := e.mustCreate("/api/tokens", map[string]any{
		"name":          "subpage-missing-scope",
		"expiresInDays": 30,
		"scopes":        []string{"system:metadata"},
	}, "token")

	// Admin updates Default config using trailing slash (matching the pinned backend contract).
	status, body := e.do(http.MethodPatch, "/api/subscription-page-configs/", map[string]any{
		"uuid": defaultUUID,
		"config": map[string]any{
			"version":          "1",
			"brandingSettings": map[string]any{"title": "Updated Brand"},
			"platforms": map[string]any{
				"ios": map[string]any{
					"apps": []map[string]any{{"name": "Prizrak-Box"}},
				},
			},
		},
	})
	if status != http.StatusOK {
		t.Fatalf("admin PATCH default config = %d: %s", status, body)
	}

	// Read-only token sees updates via both list (trailing slash) and get-by-uuid, and cannot PATCH.
	if st, data := doWithToken(subpageToken, http.MethodGet, "/api/system/metadata", nil); st != http.StatusOK {
		t.Fatalf("metadata with subpage token = %d: %s", st, data)
	}
	if st, data := doWithToken(subpageToken, http.MethodGet, "/api/subscription-page-configs/", nil); st != http.StatusOK || !strings.Contains(string(data), "Prizrak-Box") {
		t.Fatalf("list with subpage token = %d: %s", st, data)
	}
	if st, data := doWithToken(subpageToken, http.MethodGet, "/api/subscription-page-configs/"+defaultUUID, nil); st != http.StatusOK || !strings.Contains(string(data), "Updated Brand") {
		t.Fatalf("get default with subpage token = %d: %s", st, data)
	}
	if st, _ := doWithToken(subpageToken, http.MethodPatch, "/api/subscription-page-configs/", map[string]any{"uuid": defaultUUID, "name": "Nope"}); st != http.StatusForbidden {
		t.Fatalf("PATCH with read-only token = %d, want 403", st)
	}
	if st, _ := doWithToken(narrowToken, http.MethodGet, "/api/subscription-page-configs/"+defaultUUID, nil); st != http.StatusForbidden {
		t.Fatalf("GET without subscription-page-configs:get = %d, want 403", st)
	}

	// Create custom config and verify CloneSubpageConfigCommand status is aligned to 200 by ContractStatus.
	customUUID := e.mustCreate("/api/subscription-page-configs/", map[string]any{"name": "Squad Page"}, "uuid")
	if st, data := e.do(http.MethodPatch, "/api/subscription-page-configs/", map[string]any{
		"uuid":   customUUID,
		"config": map[string]any{"version": "1", "brandingSettings": map[string]any{"title": "Squad Brand"}},
	}); st != http.StatusOK {
		t.Fatalf("PATCH custom config = %d: %s", st, data)
	}
	if st, data := e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", map[string]any{"cloneFromUuid": customUUID}); st != http.StatusOK {
		t.Fatalf("POST clone status = %d, want 200 (contract status); body=%s", st, data)
	}

	// User without an external squad resolves to subpageConfigUuid = null (subpage falls back to Default).
	expire := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	if st, data := e.do(http.MethodPost, "/api/users", map[string]any{"username": "subpage_user", "expireAt": expire}); st != http.StatusCreated {
		t.Fatalf("POST /api/users = %d: %s", st, data)
	}
	var user database.User
	if err := e.db.Where("username = ?", "subpage_user").First(&user).Error; err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprint(user.ID)

	readSubpageResolution := func(ua, accept string) (*string, bool) {
		t.Helper()
		st, data := doWithToken(subpageToken, http.MethodGet, "/api/subscriptions/subpage-config/"+user.ShortUUID, map[string]any{
			"requestHeaders": map[string]string{
				"user-agent": ua,
				"accept":     accept,
			},
		})
		if st != http.StatusOK {
			t.Fatalf("GET subpage-config = %d: %s", st, data)
		}
		var env struct {
			Response struct {
				SubpageConfigUUID *string `json:"subpageConfigUuid"`
				WebpageAllowed    bool    `json:"webpageAllowed"`
			} `json:"response"`
		}
		if err := json.Unmarshal(data, &env); err != nil {
			t.Fatalf("decode subpage-config: %v; body=%s", err, data)
		}
		return env.Response.SubpageConfigUUID, env.Response.WebpageAllowed
	}

	cfgID, allowed := readSubpageResolution("Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Safari/604.1", "text/html,application/xhtml+xml")
	if cfgID != nil || !allowed {
		t.Fatalf("unassigned user browser resolution = (%v, %v), want (nil, true)", cfgID, allowed)
	}
	if _, clientAllowed := readSubpageResolution("prizrak-box/1.0", "*/*"); clientAllowed {
		t.Fatalf("VPN client headers got webpageAllowed=true, want false")
	}

	// Linking custom config to an external squad and assigning the user resolves to customUUID.
	squadUUID := e.mustCreate("/api/external-squads", map[string]any{"name": "Custom Subpage Squad"}, "uuid")
	if st, data := e.do(http.MethodPatch, "/api/external-squads", map[string]any{
		"uuid":              squadUUID,
		"subpageConfigUuid": customUUID,
	}); st != http.StatusOK {
		t.Fatalf("PATCH external squad = %d: %s", st, data)
	}
	if st, data := e.do(http.MethodPatch, "/api/users/"+userID, map[string]any{
		"externalSquadUuid": squadUUID,
	}); st != http.StatusOK {
		t.Fatalf("PATCH user externalSquadUuid = %d: %s", st, data)
	}

	cfgID, allowed = readSubpageResolution("Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) Safari/605.1.15", "text/html")
	if cfgID == nil || *cfgID != customUUID || !allowed {
		t.Fatalf("squad user resolution = (%v, %v), want (%s, true)", cfgID, allowed, customUUID)
	}
	if st, data := doWithToken(subpageToken, http.MethodGet, "/api/subscription-page-configs/"+*cfgID, nil); st != http.StatusOK || !strings.Contains(string(data), "Squad Brand") {
		t.Fatalf("GET resolved custom config = %d: %s", st, data)
	}
}
