package configrender

import (
	"reflect"
	"testing"

	"gowave/internal/database"
	"gowave/internal/testdb"
)

func TestPluginResolvesOnlyReferencedLists(t *testing.T) {
	db := testdb.Open(t)
	lists := []database.SharedList{
		{Name: "z", Config: `{"items":["last"]}`},
		{Name: "a", Config: `{"name":"old","items":["first"]}`},
		{Name: "unused", Config: `[]`},
		{Name: "empty", Config: `null`},
	}
	if err := db.Create(&lists).Error; err != nil {
		t.Fatal(err)
	}
	got, err := Plugin(db, `{"sharedLists":["ext:unused"],"rules":[{"nested":["ext:z","ext:a","ext:z","ext:missing","ext:empty"]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	want := []any{map[string]any{"name": "ext:a", "items": []any{"first"}}, map[string]any{"name": "ext:z", "items": []any{"last"}}}
	if !reflect.DeepEqual(got["sharedLists"], want) {
		t.Fatalf("resolved lists = %v", got["sharedLists"])
	}
	for _, raw := range []string{`[]`, `{"rules":["ext:unused"]}`} {
		if _, err := Plugin(db, raw); err == nil {
			t.Errorf("accepted invalid configuration %s", raw)
		}
	}
}

func TestSnippetPrecedenceAndRoutingIsolation(t *testing.T) {
	library := Snippets{
		"base": map[string]any{"dns": "base", "log": "base", "api": true, "inbounds": true, "metrics": true, "stats": true, "snippets": true},
		"override": []any{
			map[string]any{"dns": "later", "log": "later"},
			map[string]any{"routing": map[string]any{
				"rules":     []any{map[string]any{"snippet": "rule"}},
				"balancers": []any{map[string]any{"snippet": "missing"}},
			}},
		},
		"out": []any{"first", "second"},
	}
	for _, rule := range []string{"allow", "deny"} {
		library["rule"] = rule
		profile, err := Object(`{"snippets":["base","override"],"log":"explicit","outbounds":[{"snippet":"out"},{"snippet":"deleted"},{"tag":"keep"}]}`)
		if err != nil {
			t.Fatal(err)
		}
		library.Expand(profile)
		want := map[string]any{
			"log": "explicit", "dns": "later",
			"routing":   map[string]any{"rules": []any{rule}, "balancers": []any{}},
			"outbounds": []any{"first", "second", map[string]any{"tag": "keep"}},
		}
		if !reflect.DeepEqual(profile, want) {
			t.Fatalf("expanded profile = %#v, want %#v", profile, want)
		}
	}
}
