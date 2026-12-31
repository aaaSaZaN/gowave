package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"gowave/internal/database"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestProfileTemplates(t *testing.T) {
	e := newProbeEnv(t)
	const path = "/api/profile-templates"
	api := *e
	api.token = e.mustCreate("/api/tokens", map[string]any{"name": "templates", "expiresInDays": 1, "scopes": []string{"*"}}, "token")
	for _, route := range []string{path, "/api/profile-variables", path + "/operations/x"} {
		if code, _ := api.do("GET", route, nil); code != 403 {
			t.Fatalf("token access to %s: %d", route, code)
		}
	}
	call := func(method, url string, body any, want int) map[string]any {
		t.Helper()
		code, raw := e.do(method, url, body)
		if code != want {
			t.Fatalf("%s %s: %d %s", method, url, code, raw)
		}
		if want != 200 {
			return nil
		}
		var result struct{ Response map[string]any }
		if err := json.Unmarshal(raw, &result); err != nil {
			t.Fatal(err)
		}
		return result.Response
	}
	check := func(body map[string]any) map[string]any {
		t.Helper()
		plan := call("POST", path+"/preview", body, 200)
		body["token"] = plan["token"]
		return plan
	}
	save := func(body map[string]any) string {
		t.Helper()
		check(body)
		return call("POST", path+"/apply", body, 200)["uuid"].(string)
	}
	create := func(value any) {
		t.Helper()
		if err := e.db.Create(value).Error; err != nil {
			t.Fatal(err)
		}
	}
	create(&database.ConfigProfileSnippet{Name: "direct", Snippet: `[{"protocol":"freedom"}]`})
	const source = `{"inbounds":[{"tag":{{json .Vars.tag}},"protocol":"vless","port":{{.Vars.port}}}],"outbounds":[{"snippet":"direct"}]}`
	tmpl := save(map[string]any{"kind": "template", "name": "Base", "source": source})
	vars := save(map[string]any{"kind": "variables", "name": "DE vars", "source": `{"port":443,"tag":"DE-1","privateKey":"hidden-secret"}`})
	link := map[string]any{"kind": "profile", "templateUuid": tmpl, "variablesUuid": vars, "name": "Germany"}
	plan := check(link)
	if !strings.Contains(string(mustJSON(plan)), "freedom") {
		t.Fatal(plan)
	}
	var count int64
	if e.db.Model(&database.ConfigProfile{}).Where("name = ?", "Germany").Count(&count); count != 0 {
		t.Fatal("preview persisted")
	}
	de := save(link)
	link["name"] = "Duplicate"
	call("POST", path+"/preview", link, 400)
	link["name"] = "Finland"
	link["variablesUuid"] = save(map[string]any{"kind": "variables", "name": "FI vars", "source": `{"port":8443,"tag":"FI-1"}`})
	fi := save(link)
	other := save(map[string]any{"kind": "template", "name": "Other", "source": `{"custom":{{.Vars.port}}}`})
	save(map[string]any{"kind": "profile", "templateUuid": other, "variablesUuid": vars, "name": "Backup"})
	if strings.Contains(string(mustJSON(call("GET", path, nil, 200))), "hidden-secret") {
		t.Fatal("secret leaked")
	}
	call("PATCH", "/api/config-profiles", map[string]any{"uuid": de, "config": map[string]any{}}, 400)
	var inbound database.ConfigProfileInbound
	if err := e.db.First(&inbound, "profile_uuid = ?", de).Error; err != nil {
		t.Fatal(err)
	}
	create(&database.Node{UUID: uuid.NewString(), Name: "DE", Address: "de.test", ActiveConfigProfileUUID: &de})
	create(&database.Node{UUID: uuid.NewString(), Name: "FI", Address: "fi.test", ActiveConfigProfileUUID: &fi})
	create(&database.Node{UUID: uuid.NewString(), Name: "Offline", Address: "disabled.test", IsDisabled: true, ActiveConfigProfileUUID: &de})
	create(&database.Host{UUID: uuid.NewString(), Remark: "DE Host", Address: "test", ConfigProfileInboundUUID: &inbound.UUID})
	edit := call("GET", path+"/"+tmpl, nil, 200)
	edit["kind"] = "template"
	edit["source"] = source + " "
	if res := call("POST", path+"/preview", edit, 200); len(res["profiles"].([]any)) != 2 {
		t.Fatal(res)
	}
	save(edit)
	call("POST", path+"/preview", edit, 409)
	edit = call("GET", path+"/"+tmpl, nil, 200)
	edit["kind"] = "template"
	edit["source"] = strings.Replace(source, "{{.Vars.port}}", "{{if eq .Vars.tag \"DE-1\"}}444{{else}}{{.Vars.port}}{{end}}", 1)
	check(edit)
	if err := e.db.Model(&database.ConfigProfileSnippet{}).Where("name = ?", "direct").Update("snippet", `[{"protocol":"blackhole"}]`).Error; err != nil {
		t.Fatal(err)
	}
	call("POST", path+"/apply", edit, 409)
	check(edit)
	applied := call("POST", path+"/apply", edit, 200)
	status, raw := e.do("GET", path+"/operations/"+applied["operation"].(string), nil)
	if status != 200 || !strings.Contains(string(raw), "pending") {
		t.Fatal(string(raw))
	}
	if e.db.Model(&database.Job{}).Where("kind = ?", "node-start").Count(&count); count != 1 {
		t.Fatalf("unexpected jobs: %d", count)
	}
	if err := e.db.First(&inbound, "uuid = ?", inbound.UUID).Error; err != nil || *inbound.Port != 444 {
		t.Fatalf("lost inbound: %v %v", inbound, err)
	}
	change := call("GET", "/api/profile-variables/"+vars, nil, 200)
	change["kind"] = "variables"
	call("DELETE", "/api/profile-variables/"+vars+"?revision="+change["revision"].(string), nil, 409)
	change["source"] = `{"tag":"DE-2"}`
	call("POST", path+"/preview", change, 400)
	change["source"] = `{"tag":"DE-2","port":443}`
	risk := check(change)
	if risk["destructive"] != true || !strings.Contains(string(mustJSON(risk)), "DE Host") || len(risk["profiles"].([]any)) != 2 {
		t.Fatal(risk)
	}
	call("POST", path+"/apply", change, 400)
	change["confirmRemoval"] = true
	save(change)
	for _, raw := range call("GET", path, nil, 200)["profiles"].([]any) {
		profile := raw.(map[string]any)
		if profile["uuid"] == de {
			save(map[string]any{"kind": "profile", "uuid": de, "revision": profile["revision"]})
		}
	}
	var detached database.ConfigProfile
	if err := e.db.First(&detached, "uuid = ?", de).Error; err != nil || detached.TemplateUUID != nil || !strings.Contains(detached.Config, "DE-2") {
		t.Fatal(detached, err)
	}
}

func TestProfileApplyRollsBackWhenEnqueueFails(t *testing.T) {
	e := newProbeEnv(t)
	src := database.ConfigTemplate{ConfigSource: database.ConfigSource{UUID: uuid.NewString(), Name: "Base", Revision: uuid.NewString()}, Source: `{"inbounds":[]}`}
	profile := database.ConfigProfile{UUID: uuid.NewString(), Name: "Site", TemplateUUID: &src.UUID, Config: src.Source}
	node := database.Node{UUID: uuid.NewString(), Name: "Site", Address: "site.invalid", ActiveConfigProfileUUID: &profile.UUID}
	for _, record := range []any{&src, &profile, &node} {
		if err := e.db.Create(record).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.Callback().Create().Before("gorm:create").Register("test:reject_job", func(tx *gorm.DB) {
		if tx.Statement.Table == "jobs" {
			tx.AddError(errors.New("queue unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"kind": "template", "uuid": src.UUID, "name": src.Name, "revision": src.Revision, "source": `{"inbounds":[{"tag":"site","protocol":"vless"}]}`}
	body["token"] = e.mustCreate("/api/profile-templates/preview", body, "token")
	if status, raw := e.do("POST", "/api/profile-templates/apply", body); status != 400 || !strings.Contains(string(raw), "queue unavailable") {
		t.Fatalf("%d %s", status, raw)
	}
	var after database.ConfigTemplate
	if err := e.db.First(&after, "uuid = ?", src.UUID).Error; err != nil || after.Revision != src.Revision || after.Source != src.Source {
		t.Fatal("source not rolled back", err)
	}
	var stored database.ConfigProfile
	if err := e.db.Preload("Inbounds").First(&stored, "uuid = ?", profile.UUID).Error; err != nil || stored.Config != profile.Config || len(stored.Inbounds) != 0 {
		t.Fatal("profile not rolled back", err)
	}
}

func TestSnippetSyncOnlyRestartsProfilesWithReferences(t *testing.T) {
	e := newProbeEnv(t)
	var wanted string
	for i, raw := range []string{`{"outbounds":[{"snippet":"direct"}]}`, `{"outbounds":[{"tag":"direct"}]}`, `{"snippets":["direct"]}`} {
		name := fmt.Sprintf("profile-%d", i)
		p := database.ConfigProfile{UUID: uuid.NewString(), Name: name, Config: raw}
		n := database.Node{UUID: uuid.NewString(), Address: name + ".invalid", Name: name, ActiveConfigProfileUUID: &p.UUID, IsDisabled: i == 2}
		if i == 0 {
			wanted = n.UUID
		}
		if err := e.db.Create(&p).Error; err != nil {
			t.Fatal(err)
		}
		if err := e.db.Create(&n).Error; err != nil {
			t.Fatal(err)
		}
	}
	// Sync also runs after deletion, when the snippet itself no longer exists.
	if status, data := e.do("POST", "/api/snippets/actions/sync", map[string]string{"name": "direct"}); status >= 300 {
		t.Fatalf("%d %s", status, data)
	}
	var targets []string
	if err := e.db.Model(&database.Job{}).Where("kind = ?", "node-start").Pluck("target", &targets).Error; err != nil || len(targets) != 1 || targets[0] != wanted {
		t.Fatal(targets, err)
	}
}
