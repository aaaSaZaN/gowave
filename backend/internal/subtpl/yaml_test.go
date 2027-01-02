package subtpl

import (
	"reflect"
	"strings"
	"testing"

	"gowave/internal/subtpl/ojson"
)

func TestYAMLTemplateMergePriority(t *testing.T) {
	raw := `first: &first {name: first, port: 443, enabled: true}
second: &second {name: second, path: /}
sources: &sources [*first, *second]
merged:
  enabled: false
  <<: *sources
  port: 8443
literal:
  "<<": unchanged
`
	got, err := LoadYAML(raw)
	if err != nil {
		t.Fatal(err)
	}
	root := got.(*ojson.Object)
	merged := root.Value("merged").(*ojson.Object)
	if merged.Value("name") != "first" || merged.Value("enabled") != false || merged.Value("port") != float64(8443) || merged.Value("path") != "/" {
		t.Fatal(ojson.Stringify(merged))
	}
	if root.Value("literal").(*ojson.Object).Value("<<") != "unchanged" {
		t.Fatal("quoted merge key interpreted")
	}
	for _, bad := range []string{"<<: 1", "<<: [{name: first}, false]", "[missing", "[!!bool invalid]", "port: !!int invalid", "ratio: !!float invalid"} {
		if _, err := LoadYAML(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestYAMLScalarRoundTrip(t *testing.T) {
	for _, value := range []string{"2026-01-01", "1e10", "0xFF", "false", "null", "\tquoted\n", "first\n  indented\nlast\n\n", "\x00\a\b\f\r\v\x1b", strings.Repeat("long value ", 20) + "end", "emoji 🌊"} {
		raw, err := DumpYAML(value)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := LoadYAML(raw); err != nil || got != value {
			t.Errorf("%q round trip via %q: %q, %v", value, raw, got, err)
		}
	}
	got, err := LoadYAML("[0x10, 1_000, 1.5, .inf, .NaN, 2026-01-01]")
	if err != nil || !reflect.DeepEqual(got, []any{float64(16), float64(1000), 1.5, nil, nil, "2026-01-01"}) {
		t.Fatalf("core schema: %#v %v", got, err)
	}
}
