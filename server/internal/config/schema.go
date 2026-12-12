package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed config.schema.json
var schemaJSON []byte

func SchemaJSON() []byte {
	return bytes.Clone(schemaJSON)
}

const (
	schemaTypeObject  = "object"
	schemaTypeArray   = "array"
	schemaTypeString  = "string"
	schemaTypeInteger = "integer"
	schemaTypeBoolean = "boolean"

	schemaFormatDuration = "duration"
)

type schemaNode struct {
	Schema               string                 `json:"$schema,omitempty"`
	Title                string                 `json:"title,omitempty"`
	Description          string                 `json:"description,omitempty"`
	Type                 string                 `json:"type,omitempty"`
	Properties           map[string]*schemaNode `json:"properties,omitempty"`
	AdditionalProperties *schemaAdditional      `json:"additionalProperties,omitempty"`
	Required             []string               `json:"required,omitempty"`
	Items                *schemaNode            `json:"items,omitempty"`
	Enum                 []string               `json:"enum,omitempty"`
	Minimum              *int64                 `json:"minimum,omitempty"`
	Maximum              *int64                 `json:"maximum,omitempty"`
	MinLength            *int                   `json:"minLength,omitempty"`
	Pattern              string                 `json:"pattern,omitempty"`
	Format               string                 `json:"format,omitempty"`
	Default              any                    `json:"default,omitempty"`
	Deprecated           bool                   `json:"deprecated,omitempty"`

	pattern *regexp.Regexp
}

type schemaAdditional struct {
	Node *schemaNode
}

func (a *schemaAdditional) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("false")) {
		a.Node = nil
		return nil
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("true")) {
		return errors.New("additionalProperties: true is not supported: name the keys, or give the schema of the values")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	a.Node = &schemaNode{}
	return dec.Decode(a.Node)
}

func parseSchema(data []byte) (*schemaNode, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	root := &schemaNode{}
	if err := dec.Decode(root); err != nil {
		return nil, fmt.Errorf("config schema: %w", err)
	}
	if err := root.prepare("config"); err != nil {
		return nil, fmt.Errorf("config schema: %w", err)
	}
	return root, nil
}

func (n *schemaNode) prepare(path string) error {
	switch n.Type {
	case schemaTypeObject:
		if n.AdditionalProperties == nil {
			return fmt.Errorf("%s: an object must say additionalProperties", path)
		}
		if (n.AdditionalProperties.Node != nil) == (n.Properties != nil) {
			return fmt.Errorf("%s: an object has named properties or a schema for every value, not the two and not neither", path)
		}
		for _, name := range n.Required {
			if _, ok := n.Properties[name]; !ok {
				return fmt.Errorf("%s: required names %q, which is not a property", path, name)
			}
		}
		for name, child := range n.Properties {
			if err := child.prepare(path + "." + name); err != nil {
				return err
			}
		}
		if n.AdditionalProperties.Node != nil {
			return n.AdditionalProperties.Node.prepare(path + ".*")
		}
	case schemaTypeArray:
		if n.Items == nil {
			return fmt.Errorf("%s: an array must say items", path)
		}
		return n.Items.prepare(path + "[]")
	case schemaTypeString:
		if n.Pattern != "" {
			re, err := regexp.Compile(n.Pattern)
			if err != nil {
				return fmt.Errorf("%s: pattern: %w", path, err)
			}
			n.pattern = re
		}
		if n.Format != "" && n.Format != schemaFormatDuration {
			return fmt.Errorf("%s: format %q is not supported", path, n.Format)
		}
	case schemaTypeInteger, schemaTypeBoolean:
	default:
		return fmt.Errorf("%s: type %q is not supported", path, n.Type)
	}
	return nil
}

var loadSchema = sync.OnceValues(func() (*schemaNode, error) {
	return parseSchema(schemaJSON)
})

type SchemaError struct {
	Problems []string
}

func (e *SchemaError) Error() string {
	if len(e.Problems) == 1 {
		return e.Problems[0]
	}
	return "the config has " + fmt.Sprint(len(e.Problems)) + " problems:\n  " + strings.Join(e.Problems, "\n  ")
}

func validateAgainstSchema(data []byte) error {
	schema, err := loadSchema()
	if err != nil {
		return err
	}
	var doc any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return err
	}
	var problems []string
	schema.check("", dropNulls(doc), &problems)
	if len(problems) == 0 {
		return nil
	}
	return &SchemaError{Problems: problems}
}

func dropNulls(v any) any {
	switch t := v.(type) {
	case map[string]any:
		for key, value := range t {
			if value == nil {
				delete(t, key)
				continue
			}
			t[key] = dropNulls(value)
		}
	case []any:
		for i, value := range t {
			t[i] = dropNulls(value)
		}
	}
	return v
}

func schemaPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func (n *schemaNode) check(path string, v any, problems *[]string) {
	at := path
	if at == "" {
		at = "the config"
	}
	report := func(format string, args ...any) {
		*problems = append(*problems, at+": "+fmt.Sprintf(format, args...))
	}
	switch n.Type {
	case schemaTypeObject:
		if v == nil {
			v = map[string]any{}
		}
		m, ok := v.(map[string]any)
		if !ok {
			report("must be a set of keys, got %s", describeValue(v))
			return
		}
		keys := make([]string, 0, len(m))
		for key := range m {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			child, known := n.Properties[key]
			if !known && n.AdditionalProperties.Node != nil {
				child, known = n.AdditionalProperties.Node, true
			}
			if !known {
				unknown := schemaPath(path, key)
				if hint := closestKey(key, n.Properties); hint != "" {
					*problems = append(*problems, fmt.Sprintf("%s: unknown key; did you mean %s?", unknown, schemaPath(path, hint)))
				} else {
					*problems = append(*problems, unknown+": unknown key")
				}
				continue
			}
			child.check(schemaPath(path, key), m[key], problems)
		}
		for _, name := range n.Required {
			if _, ok := m[name]; !ok {
				*problems = append(*problems, schemaPath(path, name)+": is required")
			}
		}
	case schemaTypeArray:
		list, ok := v.([]any)
		if !ok {
			report("must be a list, got %s", describeValue(v))
			return
		}
		for i, item := range list {
			if item == nil {
				*problems = append(*problems, fmt.Sprintf("%s[%d]: must not be empty", path, i))
				continue
			}
			n.Items.check(fmt.Sprintf("%s[%d]", path, i), item, problems)
		}
	case schemaTypeString:
		s, ok := v.(string)
		if !ok {
			report("must be a string, got %s", describeValue(v))
			return
		}
		switch {
		case len(n.Enum) > 0 && !slices.Contains(n.Enum, s):
			report("must be one of %s, got %q", strings.Join(n.Enum, ", "), s)
		case n.MinLength != nil && len([]rune(s)) < *n.MinLength:
			report("must not be empty")
		case n.Format == schemaFormatDuration:
			if _, err := time.ParseDuration(s); err != nil || (n.pattern != nil && !n.pattern.MatchString(s)) {
				report("must be a duration like 30s, 5m or 1h, got %q", s)
			}
		case n.pattern != nil && !n.pattern.MatchString(s):
			report("must match %s, got %q", n.Pattern, s)
		}
	case schemaTypeInteger:
		var i int64
		switch t := v.(type) {
		case int:
			i = int64(t)
		case int64:
			i = t
		default:
			report("must be a whole number, got %s", describeValue(v))
			return
		}
		switch {
		case n.Minimum != nil && n.Maximum != nil && (i < *n.Minimum || i > *n.Maximum):
			report("must be between %d and %d, got %d", *n.Minimum, *n.Maximum, i)
		case n.Minimum != nil && i < *n.Minimum:
			report("must be %d or more, got %d", *n.Minimum, i)
		case n.Maximum != nil && i > *n.Maximum:
			report("must be %d or less, got %d", *n.Maximum, i)
		}
	case schemaTypeBoolean:
		if _, ok := v.(bool); !ok {
			report("must be true or false, got %s", describeValue(v))
		}
	}
}

func describeValue(v any) string {
	switch t := v.(type) {
	case nil:
		return "nothing"
	case map[string]any:
		return "a set of keys"
	case []any:
		return "a list"
	case string:
		return fmt.Sprintf("the string %q", t)
	case bool:
		return fmt.Sprintf("%t", t)
	default:
		return fmt.Sprintf("%v", t)
	}
}

func closestKey(key string, properties map[string]*schemaNode) string {
	best, bestDistance := "", 3
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if d := editDistance(key, name); d < bestDistance {
			best, bestDistance = name, d
		}
	}
	return best
}

func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(rb)]
}
