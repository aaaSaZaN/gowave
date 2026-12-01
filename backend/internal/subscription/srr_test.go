package subscription

import (
	"strings"
	"testing"
)

func TestResponseRuleConditionVariants(t *testing.T) {
	tests := []struct {
		name      string
		condition string
		header    string
		present   bool
		want      bool
	}{
		{"empty header exists", `{"headerName":"X-App","operator":"EXISTS"}`, "", true, true},
		{"empty header is not missing", `{"headerName":"X-App","operator":"NOT_EXISTS"}`, "", true, false},
		{"missing header", `{"headerName":"X-App","operator":"NOT_EXISTS"}`, "", false, true},
		{"missing header does not match negated strings", `{"headerName":"x-app","operator":"NOT_EQUALS","value":"Other"}`, "", false, false},
		{"one positive value matches", `{"headerName":"x-app","operator":"STARTS_WITH","value":["Other","APP"]}`, "App/1", true, true},
		{"none of the negated values match", `{"headerName":"x-app","operator":"NOT_CONTAINS","value":["Other","Legacy"]}`, "App/1", true, true},
		{"one negated value matches", `{"headerName":"x-app","operator":"NOT_CONTAINS","value":["Other","APP"]}`, "App/1", true, false},
		{"case sensitive", `{"headerName":"x-app","operator":"EQUALS","value":["APP"],"caseSensitive":true}`, "App", true, false},
		{"regex escapes keep their case", `{"headerName":"x-app","operator":"REGEX","value":["^\\D+$"]}`, "App", true, true},
		{"invalid negative regex fails closed", `{"headerName":"x-app","operator":"NOT_REGEX","value":["("]}`, "App", true, false},
		{"numeric ordering", `{"headerName":"x-app","operator":"VERSION_GT","value":"1.9","versionPattern":"APP/([0-9.]+)"}`, "App/1.10-beta", true, true},
		{"missing version parts are zero", `{"headerName":"x-app","operator":"VERSION_EQ","value":"1.4.0"}`, " V1.4-beta ", true, true},
		{"inclusive lower bound", `{"headerName":"x-app","operator":"VERSION_GTE","value":"1.4"}`, "1.4.0", true, true},
		{"inclusive upper bound", `{"headerName":"x-app","operator":"VERSION_LTE","value":"1.4.3.8"}`, "1.4.3.7", true, true},
		{"missing capture does not match", `{"headerName":"x-app","operator":"VERSION_LT","value":"2","versionPattern":"App/1"}`, "App/1", true, false},
		{"invalid version does not match", `{"headerName":"x-app","operator":"VERSION_LT","value":"2"}`, "stable", true, false},
		{"nested groups", `{"operator":"OR","conditions":[{"headerName":"x-app","operator":"NOT_EXISTS"},{"operator":"AND","conditions":[{"headerName":"x-app","operator":"EXISTS"},{"headerName":"x-app","operator":"VERSION_LT","value":"2"}]}]}`, "1.9", true, true},
		{"conditions use truncated headers", `{"headerName":"x-app","operator":"ENDS_WITH","value":"end"}`, strings.Repeat("x", maxHeaderLength) + "end", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			headers := map[string]string{}
			if tt.present {
				headers["x-app"] = tt.header
			}
			rules := `{"version":"1","rules":[{"name":"new","enabled":true,"operator":"AND","conditions":[` + tt.condition + `],"responseType":"XRAY_BASE64"}]}`
			if got := MatchSRRRules(rules, headers, "").Matched; got != tt.want {
				t.Fatalf("matched = %v, want %v", got, tt.want)
			}
		})
	}
}
