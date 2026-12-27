package subscription

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"gowave/internal/responserules"
)

type SRRConfig struct {
	Version  string       `json:"version"`
	Settings *SRRSettings `json:"settings"`
	Rules    []SRRRule    `json:"rules"`
}

type SRRSettings struct {
	DisableSubscriptionAccessByPath bool `json:"disableSubscriptionAccessByPath"`
}

type SRRRule struct {
	Name                  string                    `json:"name"`
	Description           string                    `json:"description,omitempty"`
	Enabled               bool                      `json:"enabled"`
	Operator              string                    `json:"operator"` // "AND" or "OR"
	Conditions            []SRRCondition            `json:"conditions"`
	ResponseType          string                    `json:"responseType"`
	ResponseModifications *SRRResponseModifications `json:"responseModifications"`
}

type SRRCondition struct {
	Operator       string         `json:"operator"`
	HeaderName     string         `json:"headerName,omitempty"`
	Value          any            `json:"value,omitempty"` // string or list of strings
	CaseSensitive  *bool          `json:"caseSensitive,omitempty"`
	VersionPattern string         `json:"versionPattern,omitempty"`
	Conditions     []SRRCondition `json:"conditions,omitempty"`
}

type SRRResponseModifications struct {
	XrayJSONFormat                      string                `json:"xrayJsonFormat,omitempty"`
	Headers                             responserules.Headers `json:"headers"`
	ApplyHeadersToEnd                   bool                  `json:"applyHeadersToEnd"`
	SubscriptionTemplate                string                `json:"subscriptionTemplate,omitempty"`
	SubscriptionTemplateByExternalSquad []srrSquadTemplate    `json:"subscriptionTemplateByExternalSquad,omitempty"`
	IgnoreHostXrayJSONTemplate          bool                  `json:"ignoreHostXrayJsonTemplate"`
	IgnoreServeJSONAtBaseSubscription   bool                  `json:"ignoreServeJsonAtBaseSubscription"`
	DisableHwidCheck                    bool                  `json:"disableHwidCheck"`
	AdditionalExtendedClientsRegex      []string              `json:"additionalExtendedClientsRegex,omitempty"`
	Encryption                          *SRREncryption        `json:"encryption,omitempty"`
	ExcludeHostsByTags                  []string              `json:"excludeHostsByTags,omitempty"`
	RespondWithRemarks                  []string              `json:"respondWithRemarks,omitempty"`
}

type srrSquadTemplate struct {
	ExternalSquads []string `json:"externalSquads"`
	Template       string   `json:"template"`
}

// SRREncryption is ResponseRuleEncryptionSchema.
type SRREncryption struct {
	Method string `json:"method"`
	Key    string `json:"key"`
}

type SRRMatcherResult struct {
	OldXrayJSON  bool
	Matched      bool
	MatchedRule  *SRRRule
	ResponseType string
}

// MatchSRRRules ports ResponseRulesMatcherService.matchRules. A client type
// from the path bypasses the rules entirely.
func MatchSRRRules(rawRulesJSON string, headers map[string]string, overrideClientType string) SRRMatcherResult {
	if rawRulesJSON == "" || rawRulesJSON == "{}" || rawRulesJSON == "null" {
		return SRRMatcherResult{Matched: false}
	}
	var config SRRConfig
	if err := json.Unmarshal([]byte(rawRulesJSON), &config); err != nil {
		return SRRMatcherResult{Matched: false}
	}
	return config.Match(headers, overrideClientType)
}

// Match evaluates the rules against lower-cased request headers.
func (config *SRRConfig) Match(headers map[string]string, overrideClientType string) SRRMatcherResult {
	if overrideClientType != "" {
		if config.Settings != nil && config.Settings.DisableSubscriptionAccessByPath {
			return SRRMatcherResult{Matched: true, ResponseType: "BLOCK"}
		}
		return handleOverrideClientType(overrideClientType)
	}
	for i := range config.Rules {
		rule := &config.Rules[i]
		if !rule.Enabled {
			continue
		}
		if len(rule.Conditions) == 0 || matchConditions(rule.Operator, rule.Conditions, headers) {
			return SRRMatcherResult{Matched: true, MatchedRule: rule, ResponseType: rule.ResponseType}
		}
	}
	return SRRMatcherResult{Matched: false}
}

func matchConditions(operator string, conditions []SRRCondition, headers map[string]string) bool {
	matchAll := !strings.EqualFold(operator, "OR")
	for i := range conditions {
		if matchCondition(&conditions[i], headers) != matchAll {
			return !matchAll
		}
	}
	return matchAll
}

func matchCondition(cond *SRRCondition, headers map[string]string) bool {
	if cond.Conditions != nil {
		return matchConditions(cond.Operator, cond.Conditions, headers)
	}
	header, present := headers[strings.ToLower(cond.HeaderName)]
	switch cond.Operator {
	case "EXISTS":
		return present
	case "NOT_EXISTS":
		return !present
	}
	if !present {
		return false
	}
	header = truncateUTF16(header, maxHeaderLength)
	switch cond.Operator {
	case "VERSION_EQ", "VERSION_GT", "VERSION_GTE", "VERSION_LT", "VERSION_LTE":
		return matchVersionCondition(cond, header)
	}
	return matchStringCondition(cond, header)
}

func matchStringCondition(cond *SRRCondition, header string) bool {
	var values []any
	switch value := cond.Value.(type) {
	case string:
		values = []any{value}
	case []any:
		values = value
	}
	if len(values) == 0 {
		return false
	}
	caseSensitive := cond.CaseSensitive != nil && *cond.CaseSensitive
	operator, negated := strings.CutPrefix(cond.Operator, "NOT_")
	if !caseSensitive && operator != "REGEX" {
		header = strings.ToLower(header)
	}
	for _, raw := range values {
		value, ok := raw.(string)
		if !ok {
			return false
		}
		if !caseSensitive && operator != "REGEX" {
			value = strings.ToLower(value)
		}
		var matches bool
		switch operator {
		case "EQUALS":
			matches = header == value
		case "CONTAINS":
			matches = strings.Contains(header, value)
		case "STARTS_WITH":
			matches = strings.HasPrefix(header, value)
		case "ENDS_WITH":
			matches = strings.HasSuffix(header, value)
		case "REGEX":
			if !caseSensitive {
				value = "(?i)" + value
			}
			re, err := regexp.Compile(value)
			if err != nil {
				return false
			}
			matches = re.MatchString(header)
		default:
			return false
		}
		if matches {
			return !negated
		}
	}
	return negated
}

var versionPrefix = regexp.MustCompile(`(?i)^v?([0-9]+(?:\.[0-9]+)*)`)

func matchVersionCondition(cond *SRRCondition, header string) bool {
	if cond.VersionPattern != "" {
		pattern, err := regexp.Compile("(?i)" + cond.VersionPattern)
		if err != nil {
			return false
		}
		match := pattern.FindStringSubmatch(header)
		if len(match) < 2 {
			return false
		}
		header = match[1]
	}
	value, _ := cond.Value.(string)
	left := versionPrefix.FindStringSubmatch(strings.TrimSpace(header))
	right := versionPrefix.FindStringSubmatch(strings.TrimSpace(value))
	if left == nil || right == nil {
		return false
	}
	compare := compareVersionParts(strings.Split(left[1], "."), strings.Split(right[1], "."))
	switch cond.Operator {
	case "VERSION_EQ":
		return compare == 0
	case "VERSION_GT":
		return compare > 0
	case "VERSION_GTE":
		return compare >= 0
	case "VERSION_LT":
		return compare < 0
	default: // VERSION_LTE
		return compare <= 0
	}
}

func compareVersionParts(left, right []string) float64 {
	for i := range max(len(left), len(right)) {
		var a, b float64
		if i < len(left) {
			a, _ = strconv.ParseFloat(left[i], 64)
		}
		if i < len(right) {
			b, _ = strconv.ParseFloat(right[i], 64)
		}
		if diff := a - b; diff != 0 {
			return diff
		}
	}
	return 0
}

// handleOverrideClientType maps REQUEST_TEMPLATE_TYPE path values.
func handleOverrideClientType(clientType string) SRRMatcherResult {
	switch clientType {
	case "stash":
		return SRRMatcherResult{Matched: true, ResponseType: "STASH"}
	case "singbox":
		return SRRMatcherResult{Matched: true, ResponseType: "SINGBOX"}
	case "mihomo":
		return SRRMatcherResult{Matched: true, ResponseType: "MIHOMO"}
	case "json-old":
		return SRRMatcherResult{Matched: true, ResponseType: "XRAY_JSON", OldXrayJSON: true}
	case "json", "v2ray-json":
		return SRRMatcherResult{Matched: true, ResponseType: "XRAY_JSON"}
	case "clash":
		return SRRMatcherResult{Matched: true, ResponseType: "CLASH"}
	default:
		return SRRMatcherResult{Matched: true, ResponseType: "BLOCK"}
	}
}
