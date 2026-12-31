package configrender

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/template"
	"text/template/parse"
)

const MaxOutput = 4 << 20

type renderBuffer struct {
	bytes.Buffer
	writes int
}

func (b *renderBuffer) Write(p []byte) (int, error) {
	b.writes++
	if b.writes > 100000 {
		return 0, errors.New("template iteration limit exceeded")
	}
	if len(p) > MaxOutput-b.Len() {
		return 0, errors.New("template output exceeds 4 MiB")
	}
	return b.Buffer.Write(p)
}

func ParseTemplate(source string) (*template.Template, error) {
	if strings.TrimSpace(source) == "" || len(source) > 1<<20 {
		return nil, errors.New("template must contain 1 byte to 1 MiB")
	}
	t, err := template.New("config").Option("missingkey=error").Funcs(template.FuncMap{
		"json": func(v any) (string, error) { b, err := json.Marshal(v); return string(b), err },
	}).Parse(source)
	if err != nil {
		return nil, err
	}
	for _, part := range t.Templates() {
		boundLoops(part.Tree.Root)
	}
	return t, nil
}

// A range can do arbitrary work without emitting any JSON. Insert an empty
// write at each iteration so even empty and nested loops consume the budget.
func boundLoops(list *parse.ListNode) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		var branch *parse.BranchNode
		switch n := node.(type) {
		case *parse.RangeNode:
			n.List.Nodes = append([]parse.Node{&parse.TextNode{NodeType: parse.NodeText, Pos: n.Pos}}, n.List.Nodes...)
			branch = &n.BranchNode
		case *parse.IfNode:
			branch = &n.BranchNode
		case *parse.WithNode:
			branch = &n.BranchNode
		default:
			continue
		}
		boundLoops(branch.List)
		boundLoops(branch.ElseList)
	}
}

func Object(raw string) (map[string]any, error) {
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			return nil, fmt.Errorf("invalid JSON at byte %d: %w", syntax.Offset, err)
		}
		return nil, err
	}
	if obj == nil || dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected a single JSON object")
	}
	return obj, nil
}

// json.Number has string semantics in text/template (even zero is true).
// Preserve integer precision and let comparisons such as eq .Vars.port 443 work.
func numericValues(input any) any {
	switch v := input.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if n, err := v.Float64(); err == nil {
			return n
		}
	case map[string]any:
		for k, item := range v {
			v[k] = numericValues(item)
		}
	case []any:
		for i, item := range v {
			v[i] = numericValues(item)
		}
	}
	return input
}

func Variables(raw string) (map[string]any, error) {
	vars, err := Object(raw)
	if err == nil {
		numericValues(vars)
	}
	return vars, err
}

func Render(t *template.Template, variables map[string]any) (map[string]any, error) {
	var output renderBuffer
	if err := t.Execute(&output, struct{ Vars map[string]any }{variables}); err != nil {
		return nil, err
	}
	obj, err := Object(output.String())
	if err != nil {
		return nil, fmt.Errorf("rendered config: %w", err)
	}
	return obj, nil
}
