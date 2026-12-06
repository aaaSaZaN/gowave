package subtemplates

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"gowave/config"
	"gowave/internal/database"
	"gowave/internal/notify"
	"gowave/internal/testdb"
)

type testEnv struct {
	t      *testing.T
	db     *gorm.DB
	router chi.Router
}

func newTestEnv(t *testing.T) *testEnv {
	t.Helper()
	db := testdb.Open(t)
	h := NewHandler(db)
	r := chi.NewRouter()
	r.Get("/api/subscription-templates", h.GetAllTemplates)
	r.Post("/api/subscription-templates", h.CreateTemplate)
	r.Get("/api/subscription-templates/{uuid}", h.GetTemplateByUuid)
	r.Patch("/api/subscription-templates", h.UpdateTemplate)
	r.Delete("/api/subscription-templates/{uuid}", h.DeleteTemplate)
	r.Post("/api/subscription-templates/actions/reorder", h.ReorderTemplates)
	r.Get("/api/subscription-templates/tags", h.GetTemplateTags)
	r.Patch("/api/subscription-templates/tags", h.SetTemplateTags)

	r.Get("/api/subscription-page-configs", h.GetAllConfigs)
	r.Post("/api/subscription-page-configs", h.CreateConfig)
	r.Get("/api/subscription-page-configs/{uuid}", h.GetConfigByUuid)
	r.Patch("/api/subscription-page-configs", h.UpdateConfig)
	r.Delete("/api/subscription-page-configs/{uuid}", h.DeleteConfig)
	r.Post("/api/subscription-page-configs/actions/clone", h.CloneConfig)
	r.Post("/api/subscription-page-configs/actions/reorder", h.ReorderConfigs)
	r.Get("/api/subscription-page-configs/tags", h.GetConfigTags)
	r.Patch("/api/subscription-page-configs/tags", h.SetConfigTags)

	return &testEnv{t: t, db: db, router: r}
}

func (e *testEnv) enableWebhooks() {
	e.t.Helper()
	notifier, err := notify.New(&config.Config{
		Notifications: config.NotificationsConfig{
			WebhookEnabled:      true,
			WebhookURLs:         []string{"https://hooks.example.com/subpage"},
			WebhookSecretHeader: strings.Repeat("x", 32),
		},
	})
	if err != nil {
		e.t.Fatalf("notify.New: %v", err)
	}
	notify.SetDefault(notifier)
	e.t.Cleanup(func() { notify.SetDefault(nil) })
}

func (e *testEnv) do(method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	var buf bytes.Buffer
	if body != nil {
		switch v := body.(type) {
		case string:
			buf.WriteString(v)
		default:
			if err := json.NewEncoder(&buf).Encode(v); err != nil {
				e.t.Fatalf("encode request body: %v", err)
			}
		}
	}
	req := httptest.NewRequest(method, path, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.router.ServeHTTP(w, req)
	return w
}

type templateDTO struct {
	UUID                string          `json:"uuid"`
	ViewPosition        int             `json:"viewPosition"`
	Name                string          `json:"name"`
	Tags                []string        `json:"tags"`
	TemplateType        string          `json:"templateType"`
	TemplateJSON        json.RawMessage `json:"templateJson"`
	EncodedTemplateYAML *string         `json:"encodedTemplateYaml"`
}

type subpageConfigDTO struct {
	UUID         string          `json:"uuid"`
	ViewPosition int             `json:"viewPosition"`
	Name         string          `json:"name"`
	Tags         []string        `json:"tags"`
	Config       json.RawMessage `json:"config"`
}

type webhookSubpageEvent struct {
	Scope string `json:"scope"`
	Event string `json:"event"`
	Data  struct {
		SubpageConfig struct {
			Action string `json:"action"`
			UUID   string `json:"uuid"`
		} `json:"subpageConfig"`
	} `json:"data"`
}

func (e *testEnv) subpageWebhookEvents() []webhookSubpageEvent {
	e.t.Helper()
	var rows []database.Job
	if err := e.db.Where("kind = ?", "webhook").Order("created_at asc, id asc").Find(&rows).Error; err != nil {
		e.t.Fatalf("query webhook jobs: %v", err)
	}
	events := make([]webhookSubpageEvent, 0, len(rows))
	for _, row := range rows {
		var wrapper struct {
			Payload string `json:"payload"`
		}
		if err := json.Unmarshal([]byte(row.Payload), &wrapper); err != nil {
			e.t.Fatalf("unmarshal job payload: %v", err)
		}
		var ev webhookSubpageEvent
		if err := json.Unmarshal([]byte(wrapper.Payload), &ev); err != nil {
			e.t.Fatalf("unmarshal webhook event: %v", err)
		}
		events = append(events, ev)
	}
	return events
}

func decodeEnvelope[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var env struct {
		Response T `json:"response"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response (%d): %v; body=%s", w.Code, err, w.Body.String())
	}
	return env.Response
}

func equalJSON(t *testing.T, got, want []byte) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("unmarshal got JSON %s: %v", got, err)
	}
	if err := json.Unmarshal(want, &b); err != nil {
		t.Fatalf("unmarshal want JSON %s: %v", want, err)
	}
	return reflect.DeepEqual(a, b)
}

func TestGetAllTemplatesSeedsDefaultsAndOrders(t *testing.T) {
	e := newTestEnv(t)

	w := e.do(http.MethodGet, "/api/subscription-templates", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	list := decodeEnvelope[struct {
		Total     int           `json:"total"`
		Templates []templateDTO `json:"templates"`
	}](t, w)
	if list.Total != 5 || len(list.Templates) != 5 {
		t.Fatalf("got total=%d len=%d, want 5", list.Total, len(list.Templates))
	}

	wantTypes := []string{"MIHOMO", "CLASH", "STASH", "SINGBOX", "XRAY_JSON"}
	for i, tpl := range list.Templates {
		if tpl.TemplateType != wantTypes[i] {
			t.Errorf("index %d: type=%q, want %q", i, tpl.TemplateType, wantTypes[i])
		}
		if tpl.Tags == nil {
			t.Errorf("index %d (%s): tags is nil, want []", i, tpl.TemplateType)
		}
		switch tpl.TemplateType {
		case "SINGBOX", "XRAY_JSON":
			if !json.Valid(tpl.TemplateJSON) || string(tpl.TemplateJSON) == "null" {
				t.Errorf("%s: expected valid JSON templateJson, got %s", tpl.TemplateType, tpl.TemplateJSON)
			}
			if tpl.EncodedTemplateYAML != nil {
				t.Errorf("%s: expected nil encodedTemplateYaml", tpl.TemplateType)
			}
		default:
			if tpl.EncodedTemplateYAML == nil || *tpl.EncodedTemplateYAML == "" {
				t.Errorf("%s: expected non-empty encodedTemplateYaml", tpl.TemplateType)
				continue
			}
			if _, err := base64.StdEncoding.DecodeString(*tpl.EncodedTemplateYAML); err != nil {
				t.Errorf("%s: encodedTemplateYaml is not valid base64: %v", tpl.TemplateType, err)
			}
		}
	}

	// Clearing the table triggers lazy default re-seeding on the next list request.
	if err := e.db.Where("1 = 1").Delete(&database.SubscriptionTemplate{}).Error; err != nil {
		t.Fatal(err)
	}
	w = e.do(http.MethodGet, "/api/subscription-templates", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status after clear = %d, want 200", w.Code)
	}
	reseeded := decodeEnvelope[struct {
		Total int `json:"total"`
	}](t, w)
	if reseeded.Total != 5 {
		t.Fatalf("reseeded total = %d, want 5", reseeded.Total)
	}
}

func TestTemplatesCRUD(t *testing.T) {
	e := newTestEnv(t)

	if w := e.do(http.MethodPost, "/api/subscription-templates", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad create status = %d, want 400", w.Code)
	}

	// Create JSON template with surrounding whitespace in name.
	w := e.do(http.MethodPost, "/api/subscription-templates", map[string]any{
		"name":         "  My Xray  ",
		"templateType": "XRAY_JSON",
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("create XRAY_JSON status = %d, body=%s", w.Code, w.Body.String())
	}
	created := decodeEnvelope[templateDTO](t, w)
	if created.UUID == "" || created.Name != "My Xray" || created.TemplateType != "XRAY_JSON" {
		t.Fatalf("unexpected created template: %+v", created)
	}
	if string(created.TemplateJSON) == "null" || created.EncodedTemplateYAML != nil {
		t.Fatalf("unexpected XRAY_JSON defaults: json=%s yaml=%v", created.TemplateJSON, created.EncodedTemplateYAML)
	}

	// Create SINGBOX, CLASH, STASH, MIHOMO, and XRAY_BASE64 templates.
	for _, tc := range []struct {
		tplType  string
		wantJSON bool
		wantYAML bool
	}{
		{"SINGBOX", true, false},
		{"MIHOMO", false, true},
		{"CLASH", false, true},
		{"STASH", false, true},
		{"XRAY_BASE64", false, false},
	} {
		cw := e.do(http.MethodPost, "/api/subscription-templates", map[string]any{
			"name":         "Custom " + tc.tplType,
			"templateType": tc.tplType,
		})
		if cw.Code != http.StatusCreated {
			t.Fatalf("create %s status = %d, body=%s", tc.tplType, cw.Code, cw.Body.String())
		}
		dto := decodeEnvelope[templateDTO](t, cw)
		hasJSON := string(dto.TemplateJSON) != "null" && len(dto.TemplateJSON) > 0
		hasYAML := dto.EncodedTemplateYAML != nil && *dto.EncodedTemplateYAML != ""
		if hasJSON != tc.wantJSON || hasYAML != tc.wantYAML {
			t.Errorf("%s: hasJSON=%v (want %v), hasYAML=%v (want %v)", tc.tplType, hasJSON, tc.wantJSON, hasYAML, tc.wantYAML)
		}
	}

	// Get by UUID and missing UUID.
	w = e.do(http.MethodGet, "/api/subscription-templates/"+created.UUID, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get status = %d, body=%s", w.Code, w.Body.String())
	}
	if got := decodeEnvelope[templateDTO](t, w); got.UUID != created.UUID || got.Name != "My Xray" {
		t.Fatalf("get mismatch: %+v", got)
	}
	if w := e.do(http.MethodGet, "/api/subscription-templates/"+uuid.NewString(), nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing get status = %d, want 404", w.Code)
	}

	// Update JSON template: verify both PATCH response and subsequent GET.
	newJSON := json.RawMessage(`{"log":{"loglevel":"debug"}}`)
	w = e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{
		"uuid":         created.UUID,
		"name":         "  Renamed Xray ",
		"templateJson": newJSON,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch XRAY_JSON status = %d, body=%s", w.Code, w.Body.String())
	}
	patched := decodeEnvelope[templateDTO](t, w)
	if patched.Name != "Renamed Xray" || !equalJSON(t, patched.TemplateJSON, newJSON) {
		t.Fatalf("PATCH response mismatch: name=%q json=%s", patched.Name, patched.TemplateJSON)
	}

	w = e.do(http.MethodGet, "/api/subscription-templates/"+created.UUID, nil)
	fetched := decodeEnvelope[templateDTO](t, w)
	if fetched.Name != "Renamed Xray" || !equalJSON(t, fetched.TemplateJSON, newJSON) {
		t.Fatalf("GET after PATCH mismatch: name=%q json=%s", fetched.Name, fetched.TemplateJSON)
	}

	// Partial PATCH with templateJson: null preserves existing JSON.
	w = e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{
		"uuid":         created.UUID,
		"name":         "Still Xray",
		"templateJson": nil,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("partial patch status = %d, body=%s", w.Code, w.Body.String())
	}
	if partial := decodeEnvelope[templateDTO](t, w); partial.Name != "Still Xray" || !equalJSON(t, partial.TemplateJSON, newJSON) {
		t.Fatalf("partial patch lost data: name=%q json=%s", partial.Name, partial.TemplateJSON)
	}

	// No-op PATCH on an existing template still returns 200.
	if w := e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{"uuid": created.UUID}); w.Code != http.StatusOK {
		t.Fatalf("no-op PATCH status = %d, want 200; body=%s", w.Code, w.Body.String())
	}

	// Update YAML template with base64 content and verify raw non-base64 fallback.
	var mihomo database.SubscriptionTemplate
	if err := e.db.Where("template_type = ? AND name = ?", "MIHOMO", "Custom MIHOMO").First(&mihomo).Error; err != nil {
		t.Fatal(err)
	}
	wantYAML := "mixed-port: 7890\nmode: rule\n"
	encodedYAML := base64.StdEncoding.EncodeToString([]byte(wantYAML))
	w = e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{
		"uuid":                mihomo.UUID,
		"encodedTemplateYaml": encodedYAML,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch MIHOMO status = %d, body=%s", w.Code, w.Body.String())
	}
	patchedYAML := decodeEnvelope[templateDTO](t, w)
	if patchedYAML.EncodedTemplateYAML == nil || *patchedYAML.EncodedTemplateYAML != encodedYAML {
		t.Fatalf("PATCH response encodedTemplateYaml = %v, want %q", patchedYAML.EncodedTemplateYAML, encodedYAML)
	}

	rawFallback := "port: 7891 # not-base64!"
	w = e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{
		"uuid":                mihomo.UUID,
		"encodedTemplateYaml": rawFallback,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("raw YAML patch status = %d, body=%s", w.Code, w.Body.String())
	}
	gotFallback := decodeEnvelope[templateDTO](t, w)
	decoded, err := base64.StdEncoding.DecodeString(*gotFallback.EncodedTemplateYAML)
	if err != nil || string(decoded) != rawFallback {
		t.Fatalf("decoded fallback YAML = %q (err=%v), want %q", decoded, err, rawFallback)
	}

	// Unknown UUID and invalid JSON on update.
	if w := e.do(http.MethodPatch, "/api/subscription-templates", map[string]any{"uuid": uuid.NewString(), "name": "Nope"}); w.Code != http.StatusNotFound {
		t.Fatalf("missing patch status = %d, want 404", w.Code)
	}
	if w := e.do(http.MethodPatch, "/api/subscription-templates", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad patch status = %d, want 400", w.Code)
	}

	// Delete template.
	if w := e.do(http.MethodDelete, "/api/subscription-templates/"+created.UUID, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", w.Code)
	}
	if w := e.do(http.MethodGet, "/api/subscription-templates/"+created.UUID, nil); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete status = %d, want 404", w.Code)
	}
}

func TestTemplatesReorderAndTags(t *testing.T) {
	e := newTestEnv(t)

	list := decodeEnvelope[struct {
		Templates []templateDTO `json:"templates"`
	}](t, e.do(http.MethodGet, "/api/subscription-templates", nil)).Templates

	items := make([]map[string]any, len(list))
	wantOrder := make([]string, len(list))
	for i, tpl := range list {
		pos := len(list) - i
		items[i] = map[string]any{"uuid": tpl.UUID, "viewPosition": pos}
		wantOrder[len(list)-1-i] = tpl.UUID
	}
	w := e.do(http.MethodPost, "/api/subscription-templates/actions/reorder", map[string]any{"items": items})
	if w.Code != http.StatusOK {
		t.Fatalf("reorder status = %d, body=%s", w.Code, w.Body.String())
	}
	reordered := decodeEnvelope[struct {
		Total     int           `json:"total"`
		Templates []templateDTO `json:"templates"`
	}](t, w)
	gotOrder := make([]string, len(reordered.Templates))
	for i, tpl := range reordered.Templates {
		gotOrder[i] = tpl.UUID
	}
	if reordered.Total != len(list) || !slices.Equal(gotOrder, wantOrder) {
		t.Fatalf("reordered total=%d uuids=%v, want total=%d uuids=%v", reordered.Total, gotOrder, len(list), wantOrder)
	}

	// Set tags across two templates and verify deduplication.
	if w := e.do(http.MethodPatch, "/api/subscription-templates/tags", map[string]any{
		"uuid": list[0].UUID,
		"tags": []string{"PROD", "IOS"},
	}); w.Code != http.StatusOK {
		t.Fatalf("set tags 0 status = %d, body=%s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodPatch, "/api/subscription-templates/tags", map[string]any{
		"uuid": list[1].UUID,
		"tags": []string{"IOS", "BETA"},
	}); w.Code != http.StatusOK {
		t.Fatalf("set tags 1 status = %d, body=%s", w.Code, w.Body.String())
	}

	w = e.do(http.MethodGet, "/api/subscription-templates/tags", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get tags status = %d, body=%s", w.Code, w.Body.String())
	}
	tags := decodeEnvelope[struct {
		Tags []string `json:"tags"`
	}](t, w).Tags
	sort.Strings(tags)
	if !slices.Equal(tags, []string{"BETA", "IOS", "PROD"}) {
		t.Fatalf("tags = %v, want [BETA IOS PROD]", tags)
	}

	// Clearing tags persists an empty slice.
	if w := e.do(http.MethodPatch, "/api/subscription-templates/tags", map[string]any{
		"uuid": list[0].UUID,
		"tags": []string{},
	}); w.Code != http.StatusOK {
		t.Fatalf("clear tags status = %d, body=%s", w.Code, w.Body.String())
	}
	got := decodeEnvelope[templateDTO](t, e.do(http.MethodGet, "/api/subscription-templates/"+list[0].UUID, nil))
	if got.Tags == nil || len(got.Tags) != 0 {
		t.Fatalf("cleared tags = %#v, want []string{}", got.Tags)
	}
}

func TestSubpageConfigsDefaultAndUpdateRoundTrip(t *testing.T) {
	e := newTestEnv(t)
	e.enableWebhooks()

	w := e.do(http.MethodGet, "/api/subscription-page-configs", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("get all status = %d, body=%s", w.Code, w.Body.String())
	}
	list := decodeEnvelope[struct {
		Total   int                `json:"total"`
		Configs []subpageConfigDTO `json:"configs"`
	}](t, w)
	if list.Total != 1 || len(list.Configs) != 1 {
		t.Fatalf("got total=%d len=%d, want 1", list.Total, len(list.Configs))
	}
	def := list.Configs[0]
	if def.UUID != defaultSubpageConfigUUID || def.Name != "Default" {
		t.Fatalf("unexpected default config: uuid=%q name=%q", def.UUID, def.Name)
	}
	if def.Tags == nil {
		t.Fatalf("default config tags is nil, want []")
	}

	// Simulate editing branding, iOS app list, and localized guides in the full ~157 KB default config.
	var cfg map[string]any
	if err := json.Unmarshal(def.Config, &cfg); err != nil {
		t.Fatalf("unmarshal default config: %v", err)
	}
	cfg["brandingSettings"].(map[string]any)["title"] = "My Custom Brand"
	cfg["platforms"].(map[string]any)["ios"].(map[string]any)["apps"] = []map[string]any{
		{
			"name":     "Prizrak-Box",
			"featured": true,
			"blocks": []map[string]any{
				{
					"title":        map[string]string{"en": "Install", "ru": "Установка Призрака"},
					"description":  map[string]string{"en": "Step 1", "ru": "Инструкция для iOS (vless+xhttp)"},
					"svgIconKey":   "PrizrakBox",
					"svgIconColor": "cyan",
					"buttons":      []any{},
				},
			},
		},
	}

	w = e.do(http.MethodPatch, "/api/subscription-page-configs", map[string]any{
		"uuid":   defaultSubpageConfigUUID,
		"config": cfg,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("patch default config status = %d, body=%s", w.Code, w.Body.String())
	}
	updated := decodeEnvelope[subpageConfigDTO](t, w)
	if updated.Name != "Default" {
		t.Fatalf("name changed unexpectedly to %q", updated.Name)
	}

	// Verify GET by UUID and GET all return the updated config intact.
	for _, path := range []string{
		"/api/subscription-page-configs/" + defaultSubpageConfigUUID,
		"/api/subscription-page-configs",
	} {
		gw := e.do(http.MethodGet, path, nil)
		if gw.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d", path, gw.Code)
		}
		var rawCfg json.RawMessage
		if path == "/api/subscription-page-configs" {
			rawCfg = decodeEnvelope[struct {
				Configs []subpageConfigDTO `json:"configs"`
			}](t, gw).Configs[0].Config
		} else {
			rawCfg = decodeEnvelope[subpageConfigDTO](t, gw).Config
		}
		var got map[string]any
		if err := json.Unmarshal(rawCfg, &got); err != nil {
			t.Fatalf("unmarshal %s config: %v", path, err)
		}
		if gotTitle := got["brandingSettings"].(map[string]any)["title"]; gotTitle != "My Custom Brand" {
			t.Fatalf("GET %s title = %v, want My Custom Brand", path, gotTitle)
		}
		apps := got["platforms"].(map[string]any)["ios"].(map[string]any)["apps"].([]any)
		if len(apps) != 1 || apps[0].(map[string]any)["name"] != "Prizrak-Box" {
			t.Fatalf("GET %s ios apps = %#v, want [Prizrak-Box]", path, apps)
		}
	}

	// Rename-only PATCH and config: null both preserve the saved config.
	w = e.do(http.MethodPatch, "/api/subscription-page-configs", map[string]any{
		"uuid":   defaultSubpageConfigUUID,
		"name":   "  Main Page  ",
		"config": nil,
	})
	if w.Code != http.StatusOK {
		t.Fatalf("rename status = %d, body=%s", w.Code, w.Body.String())
	}
	renamed := decodeEnvelope[subpageConfigDTO](t, w)
	if renamed.Name != "Main Page" || !strings.Contains(string(renamed.Config), "Установка Призрака") {
		t.Fatalf("rename lost name or config: name=%q hasGuide=%v", renamed.Name, strings.Contains(string(renamed.Config), "Установка Призрака"))
	}

	// Both updates emitted service.subpage_config_changed webhook jobs.
	events := e.subpageWebhookEvents()
	if len(events) != 2 {
		t.Fatalf("got %d webhook events, want 2: %+v", len(events), events)
	}
	for i, ev := range events {
		if ev.Scope != "service" || ev.Event != "service.subpage_config_changed" ||
			ev.Data.SubpageConfig.Action != "UPDATED" || ev.Data.SubpageConfig.UUID != defaultSubpageConfigUUID {
			t.Fatalf("event[%d] mismatch: %+v", i, ev)
		}
	}
}

func TestSubpageConfigsReseedWhenEmpty(t *testing.T) {
	e := newTestEnv(t)

	if err := e.db.Where("1 = 1").Delete(&database.SubscriptionPageConfig{}).Error; err != nil {
		t.Fatal(err)
	}
	w := e.do(http.MethodGet, "/api/subscription-page-configs", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	list := decodeEnvelope[struct {
		Total   int                `json:"total"`
		Configs []subpageConfigDTO `json:"configs"`
	}](t, w)
	if list.Total != 1 || len(list.Configs) != 1 || list.Configs[0].UUID != defaultSubpageConfigUUID {
		t.Fatalf("unexpected reseeded configs: total=%d configs=%+v", list.Total, list.Configs)
	}
}

func TestSubpageConfigsCreateCloneDeleteReorderAndTags(t *testing.T) {
	e := newTestEnv(t)
	e.enableWebhooks()

	w := e.do(http.MethodPost, "/api/subscription-page-configs", map[string]any{"name": "  VIP Page  "})
	if w.Code != http.StatusCreated {
		t.Fatalf("create status = %d, body=%s", w.Code, w.Body.String())
	}
	created := decodeEnvelope[subpageConfigDTO](t, w)
	if created.UUID == "" || created.Name != "VIP Page" {
		t.Fatalf("unexpected created config: %+v", created)
	}

	// Update config and tags before cloning.
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs", map[string]any{
		"uuid":   created.UUID,
		"config": map[string]any{"version": "1", "marker": "vip-only"},
	}); w.Code != http.StatusOK {
		t.Fatalf("patch created status = %d, body=%s", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs/tags", map[string]any{
		"uuid": created.UUID,
		"tags": []string{"VIP", "RU"},
	}); w.Code != http.StatusOK {
		t.Fatalf("set tags status = %d, body=%s", w.Code, w.Body.String())
	}

	// Clone preserves edited JSON and tags.
	w = e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", map[string]any{
		"cloneFromUuid": created.UUID,
	})
	if w.Code != http.StatusCreated {
		t.Fatalf("clone status = %d, body=%s", w.Code, w.Body.String())
	}
	cloned := decodeEnvelope[subpageConfigDTO](t, w)
	if cloned.UUID == created.UUID || cloned.Name != "VIP Page (Clone)" {
		t.Fatalf("unexpected cloned config: uuid=%q name=%q", cloned.UUID, cloned.Name)
	}
	if !strings.Contains(string(cloned.Config), "vip-only") || !slices.Equal(cloned.Tags, []string{"VIP", "RU"}) {
		t.Fatalf("clone did not copy config/tags: config=%s tags=%v", cloned.Config, cloned.Tags)
	}

	// Reorder configs.
	w = e.do(http.MethodPost, "/api/subscription-page-configs/actions/reorder", map[string]any{
		"items": []map[string]any{
			{"uuid": cloned.UUID, "viewPosition": 1},
			{"uuid": created.UUID, "viewPosition": 2},
			{"uuid": defaultSubpageConfigUUID, "viewPosition": 3},
		},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("reorder status = %d, body=%s", w.Code, w.Body.String())
	}
	reordered := decodeEnvelope[struct {
		Configs []subpageConfigDTO `json:"configs"`
	}](t, w).Configs
	if len(reordered) != 3 || reordered[0].UUID != cloned.UUID || reordered[1].UUID != created.UUID || reordered[2].UUID != defaultSubpageConfigUUID {
		t.Fatalf("unexpected reorder result: %+v", reordered)
	}

	// Deduplicated tags across configs.
	w = e.do(http.MethodGet, "/api/subscription-page-configs/tags", nil)
	tags := decodeEnvelope[struct {
		Tags []string `json:"tags"`
	}](t, w).Tags
	sort.Strings(tags)
	if !slices.Equal(tags, []string{"RU", "VIP"}) {
		t.Fatalf("tags = %v, want [RU VIP]", tags)
	}

	// Reserved default config cannot be deleted (400 A212).
	w = e.do(http.MethodDelete, "/api/subscription-page-configs/"+defaultSubpageConfigUUID, nil)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"A212"`) {
		t.Fatalf("delete default = %d %s, want 400 A212", w.Code, w.Body.String())
	}

	// Missing config returns 404 A206.
	w = e.do(http.MethodDelete, "/api/subscription-page-configs/"+uuid.NewString(), nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"A206"`) {
		t.Fatalf("delete missing = %d %s, want 404 A206", w.Code, w.Body.String())
	}

	// Deleting unlinked custom configs succeeds (204) and emits DELETED webhooks.
	for _, id := range []string{cloned.UUID, created.UUID} {
		w = e.do(http.MethodDelete, "/api/subscription-page-configs/"+id, nil)
		if w.Code != http.StatusNoContent {
			t.Fatalf("delete %s = %d %s, want 204", id, w.Code, w.Body.String())
		}
	}

	events := e.subpageWebhookEvents()
	actions := make([]string, 0, len(events))
	for _, ev := range events {
		actions = append(actions, ev.Data.SubpageConfig.Action+":"+ev.Data.SubpageConfig.UUID)
	}
	wantActions := []string{
		"CREATED:" + created.UUID,
		"UPDATED:" + created.UUID,
		"CREATED:" + cloned.UUID,
		"DELETED:" + cloned.UUID,
		"DELETED:" + created.UUID,
	}
	if !slices.Equal(actions, wantActions) {
		t.Fatalf("webhook actions = %v, want %v", actions, wantActions)
	}
}

func TestSubpageConfigsErrorPaths(t *testing.T) {
	e := newTestEnv(t)

	if w := e.do(http.MethodGet, "/api/subscription-page-configs/"+uuid.NewString(), nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing get = %d, want 404", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/subscription-page-configs", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad create = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad patch = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs", map[string]any{"uuid": uuid.NewString(), "name": "X"}); w.Code != http.StatusNotFound {
		t.Fatalf("missing patch = %d, want 404", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad clone = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", map[string]any{"cloneFromUuid": uuid.NewString()}); w.Code != http.StatusNotFound {
		t.Fatalf("missing clone = %d, want 404", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/subscription-page-configs/actions/reorder", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad reorder = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs/tags", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad tags = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPost, "/api/subscription-templates/actions/reorder", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad template reorder = %d, want 400", w.Code)
	}
	if w := e.do(http.MethodPatch, "/api/subscription-templates/tags", "{bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad template tags = %d, want 400", w.Code)
	}
}

func TestSubtemplatesRegressionFixes(t *testing.T) {
	e := newTestEnv(t)

	// 1. DeleteConfig unlinks ExternalSquad instead of failing with 500 FK error.
	w := e.do(http.MethodPost, "/api/subscription-page-configs", map[string]any{"name": "Linked"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create config = %d %s", w.Code, w.Body.String())
	}
	cfg := decodeEnvelope[subpageConfigDTO](t, w)
	sqUUID := uuid.NewString()
	if err := e.db.Create(&database.ExternalSquad{UUID: sqUUID, Name: "ext-linked", SubpageConfigUUID: &cfg.UUID}).Error; err != nil {
		t.Fatal(err)
	}
	if w := e.do(http.MethodDelete, "/api/subscription-page-configs/"+cfg.UUID, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete linked config = %d %s, want 204", w.Code, w.Body.String())
	}
	var sq database.ExternalSquad
	if err := e.db.First(&sq, "uuid = ?", sqUUID).Error; err != nil {
		t.Fatal(err)
	}
	if sq.SubpageConfigUUID != nil {
		t.Fatalf("expected ExternalSquad.SubpageConfigUUID to be nil, got %q", *sq.SubpageConfigUUID)
	}

	// 2. DeleteTemplate unlinks Host and returns 404 for missing UUID.
	w = e.do(http.MethodPost, "/api/subscription-templates", map[string]any{"name": "LinkedTpl", "templateType": "XRAY_JSON"})
	if w.Code != http.StatusCreated {
		t.Fatalf("create tpl = %d %s", w.Code, w.Body.String())
	}
	tpl := decodeEnvelope[templateDTO](t, w)
	hostUUID := uuid.NewString()
	if err := e.db.Create(&database.Host{UUID: hostUUID, Remark: "h-linked", Address: "example.test", Port: 443, XrayJsonTemplateUUID: &tpl.UUID}).Error; err != nil {
		t.Fatal(err)
	}
	if w := e.do(http.MethodDelete, "/api/subscription-templates/"+tpl.UUID, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete linked tpl = %d %s, want 204", w.Code, w.Body.String())
	}
	var host database.Host
	if err := e.db.First(&host, "uuid = ?", hostUUID).Error; err != nil {
		t.Fatal(err)
	}
	if host.XrayJsonTemplateUUID != nil {
		t.Fatalf("expected Host.XrayJsonTemplateUUID to be nil, got %q", *host.XrayJsonTemplateUUID)
	}
	var tplCount int64
	e.db.Model(&database.SubscriptionTemplate{}).Where("uuid = ?", tpl.UUID).Count(&tplCount)
	if tplCount != 0 {
		t.Fatalf("template still present after 204 delete")
	}
	w = e.do(http.MethodDelete, "/api/subscription-templates/"+uuid.NewString(), nil)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"A170"`) || !strings.Contains(w.Body.String(), `"errorCode"`) {
		t.Fatalf("delete missing tpl = %d %s, want 404 A170 httpx envelope", w.Code, w.Body.String())
	}

	// 3. Repeated CloneConfig generates unique names and emits CREATED webhook.
	w = e.do(http.MethodPost, "/api/subscription-page-configs", map[string]any{"name": "Base"})
	base := decodeEnvelope[subpageConfigDTO](t, w)
	c1 := decodeEnvelope[subpageConfigDTO](t, e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", map[string]any{"cloneFromUuid": base.UUID}))
	w2 := e.do(http.MethodPost, "/api/subscription-page-configs/actions/clone", map[string]any{"cloneFromUuid": base.UUID})
	if w2.Code != http.StatusCreated {
		t.Fatalf("second clone = %d %s, want 201", w2.Code, w2.Body.String())
	}
	c2 := decodeEnvelope[subpageConfigDTO](t, w2)
	if c1.Name != "Base (Clone)" || c2.Name != "Base (Clone 2)" {
		t.Fatalf("clone names = %q, %q", c1.Name, c2.Name)
	}

	// 4. SetConfigTags / SetTemplateTags return 404 for unknown UUID and [] for null/omitted tags.
	if w := e.do(http.MethodPatch, "/api/subscription-page-configs/tags", map[string]any{"uuid": uuid.NewString(), "tags": []string{"A"}}); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"A206"`) {
		t.Fatalf("set config tags missing = %d %s, want 404 A206", w.Code, w.Body.String())
	}
	if w := e.do(http.MethodPatch, "/api/subscription-templates/tags", map[string]any{"uuid": uuid.NewString(), "tags": []string{"A"}}); w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"A170"`) {
		t.Fatalf("set template tags missing = %d %s, want 404 A170", w.Code, w.Body.String())
	}
	w = e.do(http.MethodPatch, "/api/subscription-page-configs/tags", map[string]any{"uuid": base.UUID})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tags":[]`) {
		t.Fatalf("null config tags = %d %s, want 200 with []", w.Code, w.Body.String())
	}

	// 5. Duplicate name returns 400 with upstream errorCode (A210 / A176), not 500.
	w = e.do(http.MethodPost, "/api/subscription-page-configs", map[string]any{"name": "Base"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"A210"`) {
		t.Fatalf("duplicate create config = %d %s, want 400 A210", w.Code, w.Body.String())
	}
	w = e.do(http.MethodPatch, "/api/subscription-page-configs", map[string]any{"uuid": c1.UUID, "name": "Base"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"A210"`) {
		t.Fatalf("duplicate update config = %d %s, want 400 A210", w.Code, w.Body.String())
	}
	e.do(http.MethodPost, "/api/subscription-templates", map[string]any{"name": "DupTpl", "templateType": "MIHOMO"})
	w = e.do(http.MethodPost, "/api/subscription-templates", map[string]any{"name": "DupTpl", "templateType": "MIHOMO"})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"A176"`) {
		t.Fatalf("duplicate create tpl = %d %s, want 400 A176", w.Code, w.Body.String())
	}

	// 6. Deleting one of the 5 defaults must not silently re-seed on GetAllTemplates.
	e.db.Where("name = ?", "DupTpl").Delete(&database.SubscriptionTemplate{})
	all := decodeEnvelope[struct {
		Total     int           `json:"total"`
		Templates []templateDTO `json:"templates"`
	}](t, e.do(http.MethodGet, "/api/subscription-templates", nil))
	if all.Total != 5 {
		t.Fatalf("expected 5 defaults, got %d", all.Total)
	}
	if w := e.do(http.MethodDelete, "/api/subscription-templates/"+all.Templates[0].UUID, nil); w.Code != http.StatusNoContent {
		t.Fatalf("delete default tpl = %d", w.Code)
	}
	after := decodeEnvelope[struct {
		Total int `json:"total"`
	}](t, e.do(http.MethodGet, "/api/subscription-templates", nil))
	if after.Total != 4 {
		t.Fatalf("deleted default template was re-seeded: got %d, want 4", after.Total)
	}

	// 7. Null tags on template also returns [] instead of null.
	w = e.do(http.MethodPatch, "/api/subscription-templates/tags", map[string]any{"uuid": all.Templates[1].UUID})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"tags":[]`) {
		t.Fatalf("null template tags = %d %s, want 200 with []", w.Code, w.Body.String())
	}
}
