package configrender

import (
	"strings"
	"testing"
)

func TestRender(t *testing.T) {
	tmpl, err := ParseTemplate(`{{define "port"}}{{.Vars.port}}{{end}}{"port":{{template "port" .}},"domains":{{json .Vars.domains}}{{if and .Vars.warp (eq .Vars.port 443)}},"outbounds":[{"snippet":"warp"}]{{end}}}`)
	if err != nil {
		t.Fatal(err)
	}
	vars, err := Variables(`{"port":443,"domains":["a\"{{.Vars.key}}"],"warp":true}`)
	if err != nil {
		t.Fatal(err)
	}
	obj, err := Render(tmpl, vars)
	if err != nil || obj["domains"].([]any)[0] != `a"{{.Vars.key}}` || obj["outbounds"].([]any)[0].(map[string]any)["snippet"] != "warp" {
		t.Fatalf("%v %v", obj, err)
	}
	delete(vars, "warp")
	if _, err := Render(tmpl, vars); err == nil {
		t.Fatal("missing variable accepted")
	}
	for _, bad := range []string{"[]", "null", "{}{}", "{{.Vars.key}}"} {
		if _, err := Object(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	loop, err := ParseTemplate(`{{if true}}{{range 100001}}{{end}}{{end}}{}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(loop, nil); err == nil || !strings.Contains(err.Error(), "iteration limit") {
		t.Fatalf("unbounded loop: %v", err)
	}
	large, err := ParseTemplate(`{{.Vars.large}}`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Render(large, map[string]any{"large": strings.Repeat("x", MaxOutput+1)}); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatal(err)
	}
}

func TestSnippetReferences(t *testing.T) {
	library := Snippets{"routes": []any{map[string]any{"routing": map[string]any{"rules": []any{map[string]any{"snippet": "rules"}}}}}, "rules": []any{map[string]any{"type": "field"}}}
	for range 2 {
		obj, _ := Object(`{"snippets":["routes"],"outbounds":[{"snippet":"deleted"},{"tag":"unrelated"}]}`)
		refs := library.Expand(obj)
		if !refs["routes"] || !refs["rules"] || !refs["deleted"] || refs["unrelated"] {
			t.Fatal(refs)
		}
	}
}
