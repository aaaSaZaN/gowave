package subtpl

import (
	"encoding/json"
	"os"
	"testing"

	"gopkg.in/yaml.v3"
	"gowave/internal/subtpl/ojson"
)

// testdata/yaml-vectors.json comes from scripts/subscription-diff/yaml-vectors.ts
// (js-yaml dump() as bundled with upstream).
func TestDumpYAMLMatchesJsYaml(t *testing.T) {
	data, err := os.ReadFile("testdata/yaml-vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Input  json.RawMessage
		Output string
	}
	if err := json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for i, vector := range vectors {
		input, err := ojson.Parse(vector.Input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := DumpYAML(input)
		if err != nil {
			t.Fatal(err)
		}
		if got != vector.Output {
			t.Errorf("vector %d %.80s\n got: %q\nwant: %q", i, vector.Input, got, vector.Output)
		}
	}
}

func TestDumpYAMLQuotedScalarRoundTrip(t *testing.T) {
	input := "\x00\\\"\ninjected: true\n#"
	data, err := DumpYAML(input)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	if err := yaml.Unmarshal([]byte(data), &got); err != nil || got != input {
		t.Fatalf("decoding %q: got %q, %v", data, got, err)
	}
}
