package subtpl

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"gowave/internal/subtpl/ojson"
)

const hostSourcePrefix = "$host."

var hostAllowedPaths = func() [][]string {
	var paths [][]string
	for _, p := range []string{"address", "clientOverrides.serverDescription", "finalRemark", "metadata.inboundTag", "metadata.remark", "metadata.tags", "mux", "port", "protocol", "protocolOptions", "security", "securityOptions", "streamOverrides.finalMask", "streamOverrides.sockopt", "transport", "transportOptions"} {
		paths = append(paths, ojson.ToPath(p))
	}
	return paths
}()

func isAllowedHostPath(segments []string) bool {
	for _, allowed := range hostAllowedPaths {
		if len(allowed) > len(segments) {
			continue
		}
		match := true
		for i, segment := range allowed {
			if segments[i] != segment {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func isBlockedByPrimitive(target any, path string) bool {
	segments := ojson.ToPath(path)
	for index := 1; index < len(segments); index++ {
		value, ok := ojson.Get(target, segments[:index])
		if !ok || value == nil {
			continue
		}
		switch value.(type) {
		case *ojson.Object, []any:
		default:
			return true
		}
	}
	return false
}

// applyHostMapper applies operations in order to a clone of target. Flat
// targets treat destination and $self paths as single keys.
func applyHostMapper(target any, operations []any, host *Resolved, flatTargets bool) any {
	if len(operations) == 0 {
		return target
	}
	result := ojson.Clone(target)
	var hostObject *ojson.Object
	source := func(from string) (any, []string) {
		if path, ok := strings.CutPrefix(from, "$self."); ok {
			if path == "" {
				return nil, nil
			}
			if flatTargets {
				return result, []string{path}
			}
			return result, ojson.ToPath(path)
		}
		if path, ok := strings.CutPrefix(from, hostSourcePrefix); ok {
			segments := ojson.ToPath(path)
			if !isAllowedHostPath(segments) {
				return nil, nil
			}
			if hostObject == nil {
				hostObject = host.Object()
			}
			return hostObject, segments
		}
		switch raw := host.Meta.RawInbound.(type) {
		case *ojson.Object:
			if raw != nil {
				return raw, ojson.ToPath(from)
			}
		case []any:
			return raw, ojson.ToPath(from)
		}
		return nil, nil
	}
	for _, raw := range operations {
		op, ok := raw.(*ojson.Object)
		if !ok {
			continue
		}
		if when, ok := op.Value("when").(*ojson.Object); ok &&
			!matchesMapperWhen(when, host.matchedRuleName, source) {
			continue
		}
		to, _ := op.Value("to").(string)
		path := ojson.ToPath(to)
		if flatTargets {
			path = []string{to}
		} else if isBlockedByPrimitive(result, to) {
			continue
		}
		switch op.Value("op") {
		case "copy":
			from, _ := op.Value("from").(string)
			root, fromPath := source(from)
			if root == nil {
				continue
			}
			value, ok := ojson.Get(root, fromPath)
			if !ok {
				continue
			}
			result = ojson.Set(result, path, ojson.Clone(value))
		case "set":
			value, ok := op.Get("value")
			if !ok {
				value = ojson.Undefined
			}
			result = ojson.Set(result, path, renderMapperValue(value))
		case "pick":
			values, _ := op.Value("values").([]any)
			if len(values) > 0 {
				result = ojson.Set(result, path, renderMapperValue(values[Random(len(values))]))
			}
		case "unset":
			ojson.Unset(result, path)
		}
	}
	return result
}

func matchesMapperWhen(when *ojson.Object, ruleName string, source func(string) (any, []string)) bool {
	if rules, ok := when.Value("srrRule").([]any); ok {
		if ruleName == "" || !slices.Contains(rules, any(ruleName)) {
			return false
		}
	}
	if fields, ok := when.Value("match").([]any); ok {
		for _, raw := range fields {
			field, ok := raw.(*ojson.Object)
			if !ok || !matchesMapperField(field, source) {
				return false
			}
		}
	}
	return true
}

func matchesMapperField(field *ojson.Object, source func(string) (any, []string)) bool {
	root, path := source(asString(field.Value("path")))
	if root == nil {
		return false
	}
	value, present := ojson.Get(root, path)
	if exists, ok := field.Value("exists").(bool); ok {
		return (present && value != nil) == exists
	}
	if expected, ok := field.Get("equals"); ok {
		return mapperScalarEqual(value, expected)
	}
	if candidates, ok := field.Value("in").([]any); ok {
		return slices.ContainsFunc(candidates, func(candidate any) bool {
			return mapperScalarEqual(value, candidate)
		})
	}
	expected := field.Value("contains")
	switch v := value.(type) {
	case []any:
		return slices.ContainsFunc(v, func(item any) bool { return mapperScalarEqual(item, expected) })
	case string:
		part, ok := expected.(string)
		return ok && strings.Contains(v, part)
	default:
		return false
	}
}

func mapperScalarEqual(value, expected any) bool {
	switch expected.(type) {
	case string, float64, bool:
		return value == expected
	default:
		return false
	}
}

var mapperRandomToken = regexp.MustCompile(`\{uuid\}|\{(nanoid|alpha|digits|hex):(\d{1,2})\}|\{range:(\d{1,9})-(\d{1,9})\}|\{pick:([^{}]*)\}`)

func renderMapperValue(value any) any {
	switch v := value.(type) {
	case string:
		return mapperRandomToken.ReplaceAllStringFunc(v, renderMapperToken)
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = renderMapperValue(item)
		}
		return result
	case *ojson.Object:
		result := ojson.New()
		for _, key := range v.Keys() {
			result.Set(key, renderMapperValue(v.Value(key)))
		}
		return result
	default:
		return value
	}
}

func renderMapperToken(token string) string {
	if token == "{uuid}" {
		return uuid.NewString()
	}
	match := mapperRandomToken.FindStringSubmatch(token)
	if strings.HasPrefix(token, "{pick:") {
		options := strings.Split(match[5], "|")
		return options[Random(len(options))]
	}
	if match[3] != "" {
		from, _ := strconv.Atoi(match[3])
		to, _ := strconv.Atoi(match[4])
		if to < from {
			return token
		}
		value := from + Random(to-from+1)
		if strings.HasPrefix(match[3], "0") {
			return fmt.Sprintf("%0*d", len(match[3]), value)
		}
		return strconv.Itoa(value)
	}
	size, _ := strconv.Atoi(match[2])
	if size < 1 || size > 63 {
		return token
	}
	alphabets := map[string]string{
		"nanoid": "0123456789abcdefghijklmnopqrstuvwxyz",
		"alpha":  "abcdefghijklmnopqrstuvwxyz",
		"digits": "0123456789",
		"hex":    "0123456789abcdef",
	}
	alphabet := alphabets[match[1]]
	result := make([]byte, size)
	for i := range result {
		result[i] = alphabet[Random(len(alphabet))]
	}
	return string(result)
}
