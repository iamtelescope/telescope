package datasources

import (
	"encoding/json"
	"fmt"
	"strings"

	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
)

func ParseColumnsFromSchema(text string, schema []SchemaColumn) ([]ParsedColumn, FieldErrors, error) {
	if strings.TrimSpace(text) == "" {
		return []ParsedColumn{}, nil, nil
	}

	parsed, err := flycols.Parse(text, flycols.Capabilities{
		Transformers: true,
		Renderers:    true,
	})
	if err != nil {
		return nil, FieldErrors{"columns": err.Error()}, nil
	}

	byName := make(map[string]SchemaColumn, len(schema))
	for _, sc := range schema {
		byName[sc.Name] = sc
	}

	out := make([]ParsedColumn, 0, len(parsed))
	for _, fc := range parsed {
		root := fc.Name
		if len(fc.Segments) > 0 {
			root = fc.Segments[0]
		}

		sc, ok := byName[root]
		if !ok {
			return nil, FieldErrors{
				"columns": fmt.Sprintf("Source have no '%s' column", root),
			}, nil
		}

		typ := sc.Type
		jsonString := sc.JSONString
		display := ""
		if !fc.IsSegmented {
			display = sc.DisplayName
		}
		if fc.Alias != nil && *fc.Alias != "" {
			display = *fc.Alias
		} else if display == "" {
			display = TitleCase(fc.Name)
		}

		segments := fc.Segments
		if segments == nil {
			segments = []string{}
		}

		out = append(out, ParsedColumn{
			Name:         fc.Name,
			RootName:     root,
			Type:         typ,
			JSONString:   jsonString,
			DisplayName:  display,
			Transformers: toAnySlice(fc.Transformers),
			Renderers:    toAnySlice(fc.Renderers),
			Segments:     segments,
			IsSegmented:  fc.IsSegmented,
		})
	}

	return out, nil, nil
}

func ParseJSONStringValue(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 {
		return v
	}
	first := trimmed[0]
	last := trimmed[len(trimmed)-1]
	if !(first == '{' && last == '}') && !(first == '[' && last == ']') {
		return v
	}
	var parsed any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil {
		return v
	}
	return parsed
}

func TitleCase(s string) string {
	if s == "" {
		return s
	}
	parts := strings.Split(s, " ")
	for i, p := range parts {
		if p == "" {
			continue
		}
		parts[i] = strings.ToUpper(string(p[0])) + strings.ToLower(p[1:])
	}
	return strings.Join(parts, " ")
}

func toAnySlice[T any](items []T) []any {
	out := make([]any, len(items))
	for i, item := range items {
		b, err := json.Marshal(item)
		if err != nil {
			out[i] = nil
			continue
		}
		var m any
		if err := json.Unmarshal(b, &m); err != nil {
			out[i] = nil
			continue
		}
		out[i] = m
	}
	return out
}
