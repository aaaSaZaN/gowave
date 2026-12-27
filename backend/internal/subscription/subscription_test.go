package subscription

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/go-chi/chi/v5"
	"gorm.io/gorm"

	"gowave/internal/database"
	"gowave/internal/testdb"
	"gowave/internal/users"
)

func subscriptionDB(t *testing.T) (*gorm.DB, *database.User) {
	t.Helper()
	db := testdb.Open(t)
	limit := 1
	u, err := users.NewService(db).Create(users.CreateUserDTO{Username: "subscriber", ExpireAt: time.Now().UTC().Add(48 * time.Hour), TrafficLimitBytes: 1 << 30, HWIDDeviceLimit: &limit})
	if err != nil {
		t.Fatal(err)
	}
	p, i := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	squad := "33333333-3333-4333-8333-333333333333"
	models := []interface{}{
		&database.ConfigProfile{UUID: p, Name: "profile", Config: `{}`},
		&database.ConfigProfileInbound{UUID: i, ProfileUUID: p, Tag: "tag", Type: "vless", RawInbound: `{"tag":"tag","protocol":"vless","port":443,"settings":{"clients":[],"decryption":"none"},"streamSettings":{"network":"ws","security":"tls","wsSettings":{"path":"/tunnel"}}}`},
		&database.InternalSquad{UUID: squad, Name: "squad"},
		&database.InternalSquadInbound{InternalSquadUUID: squad, InboundUUID: i},
		&database.InternalSquadMember{InternalSquadUUID: squad, UserID: u.ID},
		&database.Host{UUID: "44444444-4444-4444-8444-444444444444", Remark: "visible", Address: "example.com", Port: 443, ConfigProfileUUID: &p, ConfigProfileInboundUUID: &i},
	}
	for _, m := range models {
		if err := db.Create(m).Error; err != nil {
			t.Fatal(err)
		}
	}
	return db, u
}

func TestUserWritesKeepUnrelatedSubscriptionsCached(t *testing.T) {
	db, changed := subscriptionDB(t)
	svc := users.NewService(db)
	newUser := func(name string) *database.User {
		t.Helper()
		u, err := svc.Create(users.CreateUserDTO{Username: name, ExpireAt: time.Now().UTC().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	other := newUser("other-subscriber")
	h := NewHandler(db, "sub.example", 100, time.Hour)
	for _, user := range []*database.User{changed, other} {
		if _, _, err := h.findUserWithSquads(user.ShortUUID); err != nil {
			t.Fatal(err)
		}
	}
	assertOtherCached := func() {
		t.Helper()
		if _, ok := h.userCache.Get(other.ShortUUID); !ok {
			t.Fatal("unrelated subscription was evicted")
		}
	}
	newUser("fresh-subscriber")
	assertOtherCached()
	if _, ok := h.userCache.Get(changed.ShortUUID); !ok {
		t.Fatal("creating a user evicted an existing subscription")
	}
	if _, err := svc.Update(changed.ID, map[string]interface{}{"status": "DISABLED"}); err != nil {
		t.Fatal(err)
	}
	assertOtherCached()
	if user, _, err := h.findUserWithSquads(changed.ShortUUID); err != nil || user.Status != "DISABLED" {
		t.Fatalf("subscription did not observe status change: %+v, %v", user, err)
	}
	if err := svc.BulkUpdateSquads([]uint64{changed.ID}, []string{}); err != nil {
		t.Fatal(err)
	}
	assertOtherCached()
	if _, squads, err := h.findUserWithSquads(changed.ShortUUID); err != nil || len(squads) != 0 {
		t.Fatalf("subscription did not observe removed membership: %v, %v", squads, err)
	}
	rotated, err := svc.Revoke(changed.ID, false, "")
	if err != nil {
		t.Fatal(err)
	}
	assertOtherCached()
	if _, _, err := h.findUserWithSquads(changed.ShortUUID); err == nil {
		t.Fatal("old subscription ID still resolved after revocation")
	}
	if _, _, err := h.findUserWithSquads(rotated.ShortUUID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Delete(changed.ID); err != nil {
		t.Fatal(err)
	}
	assertOtherCached()
	if _, _, err := h.findUserWithSquads(rotated.ShortUUID); err == nil {
		t.Fatal("deleted user still resolved")
	}
}

func subscriptionRouter(db *gorm.DB, domain ...string) http.Handler {
	publicDomain := "sub.example"
	if len(domain) > 0 {
		publicDomain = domain[0]
	}
	h := NewHandler(db, publicDomain, 10000, 15*time.Second)
	router := chi.NewRouter()
	router.Get("/api/sub/{shortUuid}", h.GetSubscription)
	router.Get("/api/sub/{shortUuid}/info", h.GetSubscriptionInfo)
	router.Get("/api/sub/{shortUuid}/{clientType}", h.GetSubscription)
	return router
}

func get(router http.Handler, path string, headers map[string]string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", path, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, r)
	return w
}

func setSettings(t *testing.T, db *gorm.DB, values map[string]interface{}) {
	t.Helper()
	if err := db.Model(&database.SubscriptionSetting{}).Where("1=1").Updates(values).Error; err != nil {
		t.Fatal(err)
	}
}

var curl = map[string]string{"User-Agent": "curl/8.0"}

func TestHostResponseRuleRestrictions(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rules database.StringArray
		path  string
		want  bool
	}{
		{"unrestricted", nil, "", true},
		{"matched", database.StringArray{"Other", "Selected"}, "", true},
		{"unmatched", database.StringArray{"Other"}, "", false},
		{"case sensitive", database.StringArray{"selected"}, "", false},
		{"explicit client bypass", database.StringArray{"Other"}, "/json", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, user := subscriptionDB(t)
			if err := db.Model(&database.Host{}).Where("remark = ?", "visible").Update("include_in_srr_rules", tc.rules).Error; err != nil {
				t.Fatal(err)
			}
			setSettings(t, db, map[string]interface{}{
				"response_rules": `{"version":"1","rules":[{"name":"Selected","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_BASE64"}]}`,
			})
			w := get(subscriptionRouter(db), "/api/sub/"+user.ShortUUID+tc.path, curl)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			body := w.Body.Bytes()
			if tc.path == "" {
				var err error
				body, err = base64.StdEncoding.DecodeString(w.Body.String())
				if err != nil {
					t.Fatal(err)
				}
			}
			if got := strings.Contains(string(body), "example.com"); got != tc.want {
				t.Fatalf("host present = %t, want %t: %s", got, tc.want, body)
			}
		})
	}
}

func TestResponseRuleHeaderFormats(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	for _, headers := range []string{
		`{"X-Test":"rule-value","support-url":"https://rule.example"}`,
		`[{"key":"X-Test","value":"rule-value"},{"key":"support-url","value":"https://rule.example"}]`,
	} {
		for _, atEnd := range []bool{false, true} {
			setSettings(t, db, map[string]interface{}{
				"custom_response_headers": `{"support-url":"https://global.example"}`,
				"response_rules":          fmt.Sprintf(`{"version":"1","rules":[{"name":"headers","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_BASE64","responseModifications":{"headers":%s,"applyHeadersToEnd":%t}}]}`, headers, atEnd),
			})
			w := get(router, "/api/sub/"+user.ShortUUID, curl)
			if w.Code != http.StatusOK || w.Header().Get("X-Test") != "rule-value" || w.Body.Len() == 0 {
				t.Fatalf("headers=%s atEnd=%t: %d %v %s", headers, atEnd, w.Code, w.Header(), w.Body.String())
			}
			wantSupport := "https://global.example"
			if atEnd {
				wantSupport = "https://rule.example"
			}
			if got := w.Header().Get("support-url"); got != wantSupport {
				t.Fatalf("headers=%s atEnd=%t: support-url=%s, want %s", headers, atEnd, got, wantSupport)
			}
		}
	}
}

func TestResponseRulesFollowUpstream(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	base := "/api/sub/" + user.ShortUUID

	if w := get(router, base, nil); w.Code != 403 || w.Body.String() != `{"statusCode":403,"message":"Forbidden"}` {
		t.Fatalf("missing user agent: %d %s", w.Code, w.Body.String())
	}
	// A client type in the path skips the rules.
	setSettings(t, db, map[string]interface{}{"response_rules": `{"version":"1","rules":[{"name":"b","enabled":true,"operator":"AND","conditions":[],"responseType":"BLOCK"}]}`})
	if w := get(router, base, curl); w.Code != 403 {
		t.Fatalf("block rule: %d", w.Code)
	}
	if w := get(router, base+"/json", curl); w.Code != 200 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("path override: %d %s", w.Code, w.Body.String())
	}
	if w := get(router, base+"/JSON", curl); w.Code != 403 {
		t.Fatalf("client types are case sensitive: %d", w.Code)
	}
	setSettings(t, db, map[string]interface{}{"response_rules": `{"version":"1","settings":{"disableSubscriptionAccessByPath":true},"rules":[{"name":"x","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_BASE64"}]}`})
	if w := get(router, base+"/json", curl); w.Code != 403 {
		t.Fatalf("path access disabled: %d", w.Code)
	}
	setSettings(t, db, map[string]interface{}{"response_rules": `{"version":"1","rules":[{"name":"n","enabled":true,"operator":"AND","conditions":[{"headerName":"user-agent","operator":"CONTAINS","value":"gone","caseSensitive":true}],"responseType":"STATUS_CODE_451"}]}`})
	if w := get(router, base, map[string]string{"User-Agent": "gone"}); w.Code != 451 || w.Body.String() != `{"statusCode":451,"message":"Unavailable For Legal Reasons"}` {
		t.Fatalf("451: %d %s", w.Code, w.Body.String())
	}
	if w := get(router, base, curl); w.Code != 403 {
		t.Fatalf("unmatched: %d", w.Code)
	}
	if w := get(router, "/api/sub/missing", map[string]string{"User-Agent": "gone"}); w.Code != 451 {
		t.Fatalf("rules run before the user lookup: %d", w.Code)
	}
}

func TestResponseRuleTemplateByExternalSquad(t *testing.T) {
	db, user := subscriptionDB(t)
	squad := "55555555-5555-4555-8555-555555555555"
	mustCreate(t, db, &database.ExternalSquad{UUID: squad, Name: "External"})
	if err := db.Model(user).Update("external_squad_uuid", squad).Error; err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"First", "Second", "Rule fallback", "Squad fallback"} {
		template := &database.SubscriptionTemplate{
			UUID: fmt.Sprintf("66666666-6666-4666-8666-%012d", i),
			Name: name, TemplateType: "XRAY_JSON",
			TemplateJson: fmt.Sprintf(`{"testTemplate":%q,"outbounds":[]}`, name),
		}
		mustCreate(t, db, template)
		if name == "Squad fallback" {
			mustCreate(t, db, &database.ExternalSquadTemplate{
				ExternalSquadUUID: squad, TemplateType: template.TemplateType, TemplateUUID: template.UUID,
			})
		}
	}
	for _, tt := range []struct {
		assigned string
		fallback string
		want     string
	}{
		{squad, "Rule fallback", "First"},
		{"77777777-7777-4777-8777-777777777777", "Rule fallback", "Rule fallback"},
		{"77777777-7777-4777-8777-777777777777", "", "Squad fallback"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			rules := fmt.Sprintf(`{"version":"1","rules":[{"name":"Squads","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_JSON",
				"responseModifications":{"subscriptionTemplate":%q,"subscriptionTemplateByExternalSquad":[
					{"externalSquads":[%q],"template":"First"},
					{"externalSquads":[%q],"template":"Second"}
				]}}]}`, tt.fallback, tt.assigned, tt.assigned)
			setSettings(t, db, map[string]interface{}{"response_rules": rules})
			result := get(subscriptionRouter(db), "/api/sub/"+user.ShortUUID, curl)
			if result.Code != http.StatusOK || !strings.Contains(result.Body.String(), fmt.Sprintf(`"testTemplate":%q`, tt.want)) {
				t.Fatalf("want template %q, got %d %s", tt.want, result.Code, result.Body.String())
			}
		})
	}
}

func TestBaseSubscriptionHeadersAndBody(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	base := "/api/sub/" + user.ShortUUID
	setSettings(t, db, map[string]interface{}{"custom_response_headers": `{"profile-title":"rwEncodeBase64:{{USERNAME}}","x-days":"{{DAYS_LEFT}}"}`})

	w := get(router, base, curl)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
	links, _ := base64.StdEncoding.DecodeString(w.Body.String())
	if !strings.HasPrefix(string(links), "vless://"+user.VlessUUID+"@example.com:443?") {
		t.Fatalf("links %q", links)
	}
	if got := w.Header().Get("Content-Disposition"); got != "attachment; filename=subscriber" {
		t.Fatal(got)
	}
	want := fmt.Sprintf("upload=0; download=0; total=%d; expire=%d", 1<<30, user.ExpireAt.Unix())
	if got := w.Header().Get("Subscription-Userinfo"); got != want {
		t.Fatalf("%q != %q", got, want)
	}
	if got := w.Header().Get("Profile-Title"); got != "base64:"+base64.StdEncoding.EncodeToString([]byte("subscriber")) {
		t.Fatal(got)
	}
	if got := w.Header().Get("X-Days"); got != "1" {
		t.Fatal(got)
	}
	etag := w.Header().Get("ETag")
	if !strings.HasPrefix(etag, `W/"`) {
		t.Fatal(etag)
	}
	if w := get(router, base, map[string]string{"User-Agent": "curl/8.0", "If-None-Match": etag}); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("conditional GET: %d", w.Code)
	}
	var history []database.UserSubscriptionRequestHistory
	db.Where("user_id = ?", user.ID).Find(&history)
	if len(history) != 2 || history[0].SrrResponseType != "XRAY_BASE64" || *history[0].SrrRuleName != "Fallback Base64" {
		t.Fatalf("history %+v", history)
	}

	// serveJsonAtBaseSubscription only applies to JSON-capable clients.
	setSettings(t, db, map[string]interface{}{"serve_json_at_base_subscription": true})
	if w := get(router, base, curl); w.Header().Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatal("curl got JSON")
	}
	if w := get(router, base, map[string]string{"User-Agent": "Happ/2.0"}); w.Header().Get("Content-Type") != "application/json; charset=utf-8" || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("Happ: %s", w.Body.String())
	}
}

func TestXrayJSONFormats(t *testing.T) {
	db, user := subscriptionDB(t)
	base := "/api/sub/" + user.ShortUUID
	setSettings(t, db, map[string]any{"response_rules": `{"version":"1","rules":[
 {"name":"old","enabled":true,"operator":"AND","conditions":[{"headerName":"user-agent","operator":"CONTAINS","value":"old"}],"responseType":"XRAY_JSON","responseModifications":{"xrayJsonFormat":"json-old"}},
 {"name":"new","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_JSON","responseModifications":{"xrayJsonFormat":"json"}}
 ]}`})
	router := subscriptionRouter(db)
	for _, tc := range []struct {
		path, agent string
		nested      bool
	}{
		{"", "old", true}, {"", "new", false}, {"/json", "old", false}, {"/v2ray-json", "old", false}, {"/json-old", "new", true},
	} {
		w := get(router, base+tc.path, map[string]string{"User-Agent": tc.agent})
		var configs []struct {
			Outbounds []struct{ Settings map[string]any }
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &configs) != nil || len(configs) != 1 || len(configs[0].Outbounds) == 0 {
			t.Fatalf("%s: %d %s", tc.path, w.Code, w.Body.String())
		}
		settings := configs[0].Outbounds[0].Settings
		if (settings["vnext"] != nil) != tc.nested || (settings["id"] == user.VlessUUID) == tc.nested {
			t.Fatalf("%s %s: unexpected settings %v", tc.path, tc.agent, settings)
		}
	}
}

func TestHiddenHostsReachXrayJSONInjector(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	p, i := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	if err := db.Create(&database.Host{UUID: "55555555-5555-4555-8555-555555555555", ViewPosition: 2, Remark: "hidden", Address: "hidden.example", Port: 443, IsHidden: true, ConfigProfileUUID: &p, ConfigProfileInboundUUID: &i}).Error; err != nil {
		t.Fatal(err)
	}
	db.Model(&database.SubscriptionTemplate{}).Where("template_type='XRAY_JSON'").Update("template_json", `{"remnawave":{"injectHosts":[{"selector":{"type":"remarkRegex","pattern":"hidden"},"selectFrom":"HIDDEN"}]},"outbounds":[]}`)
	if w := get(router, "/api/sub/"+user.ShortUUID+"/json", curl); w.Code != 200 || !strings.Contains(w.Body.String(), "hidden.example") {
		t.Fatalf("hidden injection %d %s", w.Code, w.Body.String())
	}
	w := get(router, "/api/sub/"+user.ShortUUID, curl)
	links, _ := base64.StdEncoding.DecodeString(w.Body.String())
	if strings.Contains(string(links), "hidden.example") {
		t.Fatal("hidden host in base64")
	}
}

func TestHwidLimitIsAtomic(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	setSettings(t, db, map[string]interface{}{"hwid_settings": `{"enabled":true,"fallbackDeviceLimit":1,"maxDevicesAnnounce":"Too many"}`})
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results <- get(router, "/api/sub/"+user.ShortUUID, map[string]string{"User-Agent": "curl/8.0", "X-HWID": fmt.Sprintf("device-number-%02d", i)})
		}(i)
	}
	wg.Wait()
	close(results)
	admitted := 0
	for w := range results {
		if w.Code != 200 {
			t.Fatalf("status %d", w.Code)
		}
		if w.Header().Get("X-Hwid-Limit") == "true" {
			if w.Header().Get("X-Hwid-Max-Devices-Reached") != "true" || w.Header().Get("Announce") != "base64:"+base64.StdEncoding.EncodeToString([]byte("Too many")) {
				t.Fatalf("limit headers %v", w.Header())
			}
			links, _ := base64.StdEncoding.DecodeString(w.Body.String())
			if strings.Contains(string(links), user.VlessUUID) {
				t.Fatal("credentials leaked")
			}
			continue
		}
		if w.Header().Get("X-Hwid-Active") != "true" {
			t.Fatal("admitted without x-hwid-active")
		}
		admitted++
	}
	if admitted != 1 {
		t.Fatalf("admitted %d devices", admitted)
	}
	var count int64
	db.Model(&database.HwidDevice{}).Where("user_id=?", user.ID).Count(&count)
	if count != 1 {
		t.Fatalf("registered %d", count)
	}
	w := get(router, "/api/sub/"+user.ShortUUID, curl)
	if w.Header().Get("X-Hwid-Not-Supported") != "true" || w.Header().Get("X-Hwid-Limit") != "true" {
		t.Fatalf("missing HWID: %v", w.Header())
	}
}

func TestHwidWriterFlushesMetadataWithoutRestoringDeletedDevices(t *testing.T) {
	db, user := subscriptionDB(t)
	h := NewHandler(db, "sub.example", 100, time.Hour)
	oldTime := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	old := database.HwidDevice{HWID: "existing", UserID: user.ID, Platform: ptr("ios"), CreatedAt: oldTime, UpdatedAt: oldTime}
	if err := db.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	h.StartRequestWriters(ctx)
	h.recordHwid(user, &hwidHeaders{HWID: "new", Platform: ptr("android")}, "192.0.2.10", false)
	h.recordHwid(user, &hwidHeaders{HWID: "new", UserAgent: ptr("Happ/1.0")}, "", false)
	h.recordHwid(user, &hwidHeaders{HWID: old.HWID, UserAgent: ptr("Happ/2.0")}, "", true)
	h.recordHwid(user, &hwidHeaders{HWID: "already-deleted", Platform: ptr("ios")}, "", true)
	cancel()
	h.WaitRequestWriters(5 * time.Second)

	var devices []database.HwidDevice
	if err := db.Where("user_id = ?", user.ID).Order("hwid").Find(&devices).Error; err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 || devices[0].HWID != old.HWID || devices[1].HWID != "new" {
		t.Fatalf("unexpected registered devices: %+v", devices)
	}
	if got := devices[0]; got.Platform == nil || *got.Platform != "ios" || got.UserAgent == nil ||
		*got.UserAgent != "Happ/2.0" || !got.UpdatedAt.After(oldTime) || !got.CreatedAt.Equal(old.CreatedAt) {
		t.Fatalf("existing device was not updated correctly: %+v", got)
	}
	if got := devices[1]; got.Platform == nil || *got.Platform != "android" || got.UserAgent == nil ||
		*got.UserAgent != "Happ/1.0" || got.RequestIP == nil || *got.RequestIP != "192.0.2.10" {
		t.Fatalf("updates for the same HWID did not merge: %+v", got)
	}
}

func TestEncryptedResponse(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	rules := fmt.Sprintf(`{"version":"1","rules":[{"name":"e","enabled":true,"operator":"AND","conditions":[],"responseType":"XRAY_BASE64","responseModifications":{"encryption":{"method":"age1","key":" %s "},"headers":[{"key":"x-early","value":"1"}]}}]}`, identity.Recipient())
	setSettings(t, db, map[string]interface{}{"response_rules": rules})
	w := get(router, "/api/sub/"+user.ShortUUID, curl)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Header().Get("X-Early") != "1" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	reader, err := age.Decrypt(armor.NewReader(strings.NewReader(w.Body.String())), identity)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := io.ReadAll(reader)
	links, _ := base64.StdEncoding.DecodeString(string(plain))
	if !strings.Contains(string(links), user.VlessUUID) {
		t.Fatalf("decrypted %q", plain)
	}
}

func TestBrowserAndInfo(t *testing.T) {
	db, user := subscriptionDB(t)
	router := subscriptionRouter(db)
	w := get(router, "/api/sub/"+user.ShortUUID, map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "text/html"})
	var body map[string]interface{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body["isFound"] != true || body["subscriptionUrl"] != "https://sub.example/"+user.ShortUUID {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := get(router, "/api/sub/missing", map[string]string{"User-Agent": "Mozilla/5.0", "Accept": "text/html"}); w.Code != 404 || w.Body.String() != `{"isFound":false,"statusCode":404,"message":"Resource not found"}` {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	w = get(router, "/api/sub/"+user.ShortUUID+"/info", nil)
	var info struct {
		Response struct {
			Links []string
			User  struct{ DaysLeft int }
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &info) != nil || len(info.Response.Links) != 1 || info.Response.User.DaysLeft != 1 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
}

func TestUserCacheTrafficUpdate(t *testing.T) {
	db, user := subscriptionDB(t)
	h := NewHandler(db, "sub.example", 100, 30*time.Second)

	router := chi.NewRouter()
	router.Get("/api/sub/{shortUuid}", h.GetSubscription)

	twoGB := int64(2 * 1024 * 1024 * 1024)
	fifteenGB := int64(15 * 1024 * 1024 * 1024)

	// User starts with 2 GB consumed traffic
	if err := db.Model(&database.UserTraffic{}).Where("id = ?", user.ID).Update("used_traffic_bytes", twoGB).Error; err != nil {
		t.Fatal(err)
	}

	// 1. Initial subscription request
	w := get(router, "/api/sub/"+user.ShortUUID, curl)
	if w.Code != 200 {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	userInfo := w.Header().Get("Subscription-Userinfo")
	expectedInitial := fmt.Sprintf("download=%d", twoGB)
	if !strings.Contains(userInfo, expectedInitial) {
		t.Fatalf("expected 2 GB in header (%s), got %q", expectedInitial, userInfo)
	}

	// Verify user is cached
	if _, ok := h.userCache.Get(user.ShortUUID); !ok {
		t.Fatal("expected user to be cached")
	}

	// 2. User smoothly consumes 15 GB more traffic in 3 chunks of 5 GB
	for chunk := 1; chunk <= 3; chunk++ {
		fiveGB := int64(5 * 1024 * 1024 * 1024)
		if err := db.Exec("UPDATE user_traffic SET used_traffic_bytes = used_traffic_bytes + ? WHERE id = ?", fiveGB, user.ID).Error; err != nil {
			t.Fatal(err)
		}
		res := get(router, "/api/sub/"+user.ShortUUID, curl)
		if res.Code != 200 {
			t.Fatalf("chunk %d: expected 200, got %d", chunk, res.Code)
		}
		expectedChunkTotal := twoGB + int64(chunk)*fiveGB
		expectedChunkHeader := fmt.Sprintf("download=%d", expectedChunkTotal)
		if !strings.Contains(res.Header().Get("Subscription-Userinfo"), expectedChunkHeader) {
			t.Fatalf("chunk %d: expected %s, got %s", chunk, expectedChunkHeader, res.Header().Get("Subscription-Userinfo"))
		}
	}

	// 3. Verify final state: total consumed is 2 GB + 15 GB = 17 GB (18253611008 bytes)
	expectedTotal := twoGB + fifteenGB
	expectedFinalHeader := fmt.Sprintf("download=%d", expectedTotal)

	// Check consecutive request (should hit cache with the updated traffic data)
	w = get(router, "/api/sub/"+user.ShortUUID, curl)
	if !strings.Contains(w.Header().Get("Subscription-Userinfo"), expectedFinalHeader) {
		t.Fatalf("expected final header %s, got %s", expectedFinalHeader, w.Header().Get("Subscription-Userinfo"))
	}
	if cached, ok := h.userCache.Get(user.ShortUUID); !ok || cached.User.Traffic.UsedTrafficBytes != uint64(expectedTotal) {
		t.Fatalf("expected cached traffic to be %d, got %+v", expectedTotal, cached)
	}

	// 4. Test admin/bot updates expiration date
	newExpire := time.Now().Add(30 * 24 * time.Hour).Truncate(time.Second)
	if err := db.Model(&database.User{}).Where("id = ?", user.ID).Update("expire_at", newExpire).Error; err != nil {
		t.Fatal(err)
	}
	w = get(router, "/api/sub/"+user.ShortUUID, curl)
	expectedExpire := fmt.Sprintf("expire=%d", newExpire.Unix())
	if !strings.Contains(w.Header().Get("Subscription-Userinfo"), expectedExpire) {
		t.Fatalf("expected updated expire %s, got %s", expectedExpire, w.Header().Get("Subscription-Userinfo"))
	}
}

func TestUserLRUCacheBasic(t *testing.T) {
	cache := newUserLRUCache(3, 50*time.Millisecond)
	if cache == nil {
		t.Fatal("expected non-nil cache")
	}

	u1 := &database.User{ID: 1, ShortUUID: "u1", Username: "user1"}
	u2 := &database.User{ID: 2, ShortUUID: "u2", Username: "user2"}
	u3 := &database.User{ID: 3, ShortUUID: "u3", Username: "user3"}
	u4 := &database.User{ID: 4, ShortUUID: "u4", Username: "user4"}

	cache.Set("u1", &CachedUserData{User: u1, InternalSquads: []string{"sq1"}}, cache.Generation())
	cache.Set("u2", &CachedUserData{User: u2, InternalSquads: []string{"sq2"}}, cache.Generation())
	cache.Set("u3", &CachedUserData{User: u3, InternalSquads: []string{"sq3"}}, cache.Generation())

	// Access u1 so u2 becomes oldest
	if _, ok := cache.Get("u1"); !ok {
		t.Fatal("expected u1 in cache")
	}

	// Add u4 -> u2 should be evicted
	cache.Set("u4", &CachedUserData{User: u4, InternalSquads: []string{"sq4"}}, cache.Generation())

	if _, ok := cache.Get("u2"); ok {
		t.Fatal("expected u2 to be evicted")
	}
	if d, ok := cache.Get("u1"); !ok || d.User.Username != "user1" {
		t.Fatal("expected u1 still in cache")
	}
	if d, ok := cache.Get("u4"); !ok || d.User.Username != "user4" {
		t.Fatal("expected u4 in cache")
	}

	// Test expiration
	time.Sleep(60 * time.Millisecond)
	if _, ok := cache.Get("u1"); ok {
		t.Fatal("expected u1 to expire after TTL")
	}
}

func TestUserLRUCacheInvalidation(t *testing.T) {
	db := testdb.Open(t)
	cache := NewHandler(db, "sub.example", 10, time.Minute).userCache

	user := database.User{ShortUUID: "inv-user", Username: "inv_user", ExpireAt: time.Now().Add(time.Hour)}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}

	cache.Set("inv-user", &CachedUserData{User: &user, InternalSquads: []string{"s1"}}, cache.Generation())
	if _, ok := cache.Get("inv-user"); !ok {
		t.Fatal("expected user in cache")
	}

	// Update user in DB -> hook should purge user cache
	if err := db.Model(&database.User{}).Where("id = ?", user.ID).Update("status", "DISABLED").Error; err != nil {
		t.Fatal(err)
	}

	if _, ok := cache.Get("inv-user"); ok {
		t.Fatal("expected user cache to be purged on user update")
	}

	// Test user_traffic raw update invalidation
	cache.Set("inv-user", &CachedUserData{User: &user, InternalSquads: []string{"s1"}}, cache.Generation())
	if _, ok := cache.Get("inv-user"); !ok {
		t.Fatal("expected user in cache")
	}
	if err := db.Exec("UPDATE user_traffic SET used_traffic_bytes = 100 WHERE id = ?", user.ID).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := cache.Get("inv-user"); ok {
		t.Fatal("expected user cache to be purged on user_traffic raw update")
	}
}

func TestUserLRUCacheConcurrent(t *testing.T) {
	cache := newUserLRUCache(100, time.Second)
	var wg sync.WaitGroup

	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			uuid := fmt.Sprintf("user-%d", id)
			cache.Set(uuid, &CachedUserData{User: &database.User{ID: uint64(id), ShortUUID: uuid}}, cache.Generation())
			for j := 0; j < 50; j++ {
				cache.Get(uuid)
			}
		}(i)
	}
	wg.Wait()
}

func TestUserCacheInvalidationDuringLoad(t *testing.T) {
	t.Run("local commit", func(t *testing.T) { testUserCacheInvalidationDuringLoad(t, false) })
	t.Run("external write and TTL", func(t *testing.T) { testUserCacheInvalidationDuringLoad(t, true) })
}

func testUserCacheInvalidationDuringLoad(t *testing.T, external bool) {
	t.Helper()
	db, user := subscriptionDB(t)
	ttl := 5 * time.Second
	h := NewHandler(db, "sub.example", 100, ttl)
	now := time.Now()
	h.userCache.now = func() time.Time { return now }
	read := make(chan struct{})
	resume := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(resume) })
	var paused atomic.Bool
	// Hold the first request after reading ACTIVE, before it can populate the cache.
	if err := db.Callback().Query().After("gorm:after_query").Register("test:pause_user_read", func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && paused.CompareAndSwap(false, true) {
			close(read)
			<-resume
		}
	}); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, _, err := h.findUserWithSquads(user.ShortUUID)
		first <- err
	}()
	select {
	case <-read:
	case <-time.After(5 * time.Second):
		t.Fatal("first request did not read user")
	}
	disable := func(tx *gorm.DB) error {
		return database.WithUserChange(tx, []uint64{user.ID}).Model(&database.User{}).Where("id = ?", user.ID).Update("status", "DISABLED").Error
	}
	if external {
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.ExecContext(t.Context(), "UPDATE users SET status = 'DISABLED'"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(ttl)
	} else if err := db.Transaction(disable); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		got, _, err := h.findUserWithSquads(user.ShortUUID)
		if err == nil && got.Status != "DISABLED" {
			err = fmt.Errorf("status after invalidation = %s", got.Status)
		}
		second <- err
	}()
	select {
	case err := <-second:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("request after invalidation joined the stale in-flight load")
	}
	release.Do(func() { close(resume) })
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	got, _, err := h.findUserWithSquads(user.ShortUUID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "DISABLED" {
		t.Fatalf("stale load repopulated cache: status = %s", got.Status)
	}
}

func BenchmarkUserLRUCache_ConcurrentGet(b *testing.B) {
	const userCount = 1000
	cache := newUserLRUCache(10000, 48*time.Hour)
	users := make([]string, userCount)
	for i := 0; i < userCount; i++ {
		uuid := fmt.Sprintf("bench-user-%04d", i)
		users[i] = uuid
		cache.Set(uuid, &CachedUserData{
			User:           &database.User{ID: uint64(i + 1), ShortUUID: uuid},
			InternalSquads: []string{"squad-1"},
		}, cache.Generation())
	}

	b.ResetTimer()
	b.SetParallelism(128)
	b.RunParallel(func(pb *testing.PB) {
		idx := 0
		for pb.Next() {
			cache.Get(users[idx%userCount])
			idx++
		}
	})
}

func BenchmarkUserLRUCache_ConcurrentMixed(b *testing.B) {
	const userCount = 1000
	cache := newUserLRUCache(10000, 48*time.Hour)
	users := make([]string, userCount)
	for i := 0; i < userCount; i++ {
		uuid := fmt.Sprintf("bench-user-%04d", i)
		users[i] = uuid
		cache.Set(uuid, &CachedUserData{
			User:           &database.User{ID: uint64(i + 1), ShortUUID: uuid},
			InternalSquads: []string{"squad-1"},
		}, cache.Generation())
	}

	b.ResetTimer()
	b.SetParallelism(128)
	b.RunParallel(func(pb *testing.PB) {
		idx := 0
		for pb.Next() {
			uuid := users[idx%userCount]
			if idx%10 == 0 {
				cache.Set(uuid, &CachedUserData{
					User:           &database.User{ID: uint64(idx + 1), ShortUUID: uuid},
					InternalSquads: []string{"squad-1"},
				}, cache.Generation())
			} else {
				cache.Get(uuid)
			}
			idx++
		}
	})
}

func TestUserLRUCachePerUserInvalidationKeepsUnrelatedColdFills(t *testing.T) {
	cache := newUserLRUCache(100, time.Minute)

	// Unrelated invalidations during a cold load must NOT drop u1.
	tok1 := cache.BeginLoad()
	for i := range 25 {
		cache.invalidateUsers([]uint64{uint64(1000 + i)})
	}
	ok := cache.SetIfFresh("u1", &CachedUserData{
		User:           &database.User{ID: 1, ShortUUID: "u1"},
		InternalSquads: []string{"sq1"},
	}, tok1)
	cache.EndLoad()
	if !ok {
		t.Fatal("unrelated invalidations blocked cold fill of u1")
	}
	if _, hit := cache.Get("u1"); !hit {
		t.Fatal("u1 missing from cache after SetIfFresh returned true")
	}

	// Invalidating the SAME user ID during its cold load MUST block publication.
	tok2 := cache.BeginLoad()
	cache.invalidateUsers([]uint64{999, 2, 1001})
	ok = cache.SetIfFresh("u2", &CachedUserData{
		User:           &database.User{ID: 2, ShortUUID: "u2"},
		InternalSquads: []string{"sq1"},
	}, tok2)
	cache.EndLoad()
	if ok {
		t.Fatal("stale load of invalidated user u2 was published")
	}
	if _, hit := cache.Get("u2"); hit {
		t.Fatal("u2 unexpectedly present in cache")
	}

	// Bulk invalidation above threshold collapses to O(1) Purge.
	big := make([]uint64, userCacheBulkPurgeThreshold)
	for i := range big {
		big[i] = uint64(50000 + i)
	}
	cache.invalidateUsers(big)
	if _, hit := cache.Get("u1"); hit {
		t.Fatal("expected bulk threshold invalidation to purge cache")
	}
}

func TestUserLRUCacheSingleflightRefetchesWhenTargetInvalidatedMidFlight(t *testing.T) {
	db := testdb.Open(t)
	user := database.User{
		ShortUUID: "sf-race",
		Username:  "sf-race",
		Status:    "ACTIVE",
		ExpireAt:  time.Now().UTC().Add(time.Hour),
		VlessUUID: "11111111-1111-4111-8111-111111111112",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&database.UserTraffic{ID: user.ID, UsedTrafficBytes: 10}).Error; err != nil {
		t.Fatal(err)
	}

	handler := NewHandler(db, "sub.example.test", 100, time.Minute)
	inQuery := make(chan struct{})
	release := make(chan struct{})
	var blocked atomic.Bool
	cbName := "test:pause_first_sub_load"
	if err := db.Callback().Query().After("gorm:query").Register(cbName, func(tx *gorm.DB) {
		if tx.Statement.Table == "users" && blocked.CompareAndSwap(false, true) {
			close(inQuery)
			<-release
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Callback().Query().Remove(cbName) })

	var firstStatus string
	var firstErr error
	done1 := make(chan struct{})
	go func() {
		defer close(done1)
		u, _, err := handler.findUserWithSquads("sf-race")
		firstErr = err
		if u != nil {
			firstStatus = u.Status
		}
	}()

	<-inQuery
	// Commit a status change while request 1 is paused mid-load.
	if err := db.Model(&database.User{}).Where("id = ?", user.ID).Update("status", "DISABLED").Error; err != nil {
		t.Fatal(err)
	}

	// Start request 2 AFTER the invalidation while request 1 is still in flight.
	var secondStatus string
	var secondErr error
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		u, _, err := handler.findUserWithSquads("sf-race")
		secondErr = err
		if u != nil {
			secondStatus = u.Status
		}
	}()
	time.Sleep(25 * time.Millisecond)
	close(release)
	<-done1
	<-done2

	if firstErr != nil || secondErr != nil {
		t.Fatalf("errors: first=%v second=%v", firstErr, secondErr)
	}
	if firstStatus != "ACTIVE" {
		t.Logf("first request saw status=%s", firstStatus)
	}
	if secondStatus != "DISABLED" {
		t.Fatalf("second request after commit saw stale status=%q, want DISABLED", secondStatus)
	}
}

func TestSubscriptionResponseCannotBecomeHTML(t *testing.T) {
	const body = "<script>alert(1)</script>"
	for _, contentType := range []string{"", "text/html", "image/svg+xml"} {
		w := httptest.NewRecorder()
		w.Header().Set("Content-Type", "text/html")
		expressSend(w, httptest.NewRequest(http.MethodGet, "/", nil), 200, contentType, body)
		if w.Header().Get("Content-Type") != "text/plain; charset=utf-8" || w.Body.String() != body {
			t.Fatalf("unexpected response %v %q", w.Header(), w.Body.String())
		}
	}
}
