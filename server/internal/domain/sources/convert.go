package sources

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/domain/datasources"

	"github.com/iamtelescope/telescope/internal/store"
)

func sourceFromStore(s store.Source, perms []string) (Source, error) {
	if perms == nil {
		perms = []string{}
	}
	data, err := decodeStoredData(s.Kind, s.Data)
	if err != nil {
		return Source{}, err
	}
	columns, err := decodeStoredColumns(s.Columns)
	if err != nil {
		return Source{}, err
	}
	columns, _ = alignFixedColumns(s.Kind, columns, false)
	columns = withDefaultDescriptions(s.Kind, columns)
	rules, err := decodeStoredSeverityRules(s.SeverityRules)
	if err != nil {
		return Source{}, err
	}
	chosen, err := decodeStoredStringList(s.DefaultChosenColumns)
	if err != nil {
		return Source{}, err
	}
	scope, err := decodeScope(s)
	if err != nil {
		return Source{}, err
	}
	return Source{
		ID:                   s.ID,
		UID:                  s.UID,
		Kind:                 s.Kind,
		Type:                 s.Type,
		Slug:                 s.Slug,
		Name:                 s.Name,
		Description:          s.Description,
		TimeColumn:           s.TimeColumn,
		DateColumn:           s.DateColumn,
		UniqColumn:           s.UniqColumn,
		SeverityColumn:       s.SeverityColumn,
		SeverityRules:        normalizeSeverityRules(rules),
		Columns:              columns,
		DefaultChosenColumns: chosen,
		SupportRawQuery:      s.SupportRawQuery,
		ExecuteQueryOnOpen:   s.ExecuteQueryOnOpen,
		ConnectionID:         s.ConnectionID,
		Data:                 data,
		QueryMode:            s.QueryMode,
		Scope:                scope,
		CreatedAt:            s.CreatedAt,
		UpdatedAt:            s.UpdatedAt,
		ManagedBy:            s.ManagedBy,
		Etag:                 s.Etag,
		Permissions:          perms,
	}, nil
}

type encodedInput struct {
	severityColumn       string
	severityRules        json.RawMessage
	columns              json.RawMessage
	defaultChosenColumns json.RawMessage
	data                 json.RawMessage
}

func encodeInput(in ValidatedInput) (encodedInput, error) {
	severityColumn, defaultChosen := kindDefaults(in)
	dcc, err := json.Marshal(defaultChosen)
	if err != nil {
		return encodedInput{}, err
	}
	rules, err := encodeSeverityRules(in.SeverityRules)
	if err != nil {
		return encodedInput{}, err
	}
	columns, err := encodeColumns(in.Columns)
	if err != nil {
		return encodedInput{}, err
	}
	data, err := encodeData(in.Kind, in.Data)
	if err != nil {
		return encodedInput{}, err
	}
	return encodedInput{
		severityColumn:       severityColumn,
		severityRules:        rules,
		columns:              columns,
		defaultChosenColumns: dcc,
		data:                 data,
	}, nil
}

func createParams(in ValidatedInput, connectionID int64) (store.CreateSourceParams, error) {
	enc, err := encodeInput(in)
	if err != nil {
		return store.CreateSourceParams{}, err
	}
	cap := sourceCapabilities[in.Kind]
	queryMode := cap.defaultQueryMd
	if queryMode == "" {
		queryMode = "separate"
	}

	contextColumns, err := contextColumnsOf(in)
	if err != nil {
		return store.CreateSourceParams{}, err
	}

	return store.CreateSourceParams{
		Kind:                 in.Kind,
		Type:                 in.Type,
		Slug:                 in.Slug,
		Name:                 in.Name,
		Description:          in.Description,
		TimeColumn:           in.TimeColumn,
		DateColumn:           in.DateColumn,
		UniqColumn:           "",
		SeverityColumn:       enc.severityColumn,
		SeverityRules:        enc.severityRules,
		Columns:              enc.columns,
		Transformers:         json.RawMessage(`[]`),
		Renderers:            json.RawMessage(`[]`),
		DefaultChosenColumns: enc.defaultChosenColumns,
		SupportRawQuery:      cap.rawQuery && in.Type != TypeGeneric,
		ExecuteQueryOnOpen:   in.ExecuteQueryOnOpen,
		ContextColumns:       contextColumns,
		ConnectionID:         &connectionID,
		Data:                 enc.data,
		QueryMode:            queryMode,
	}, nil
}

func updateParams(id int64, in ValidatedInput, connectionID int64) (store.UpdateSourceParams, error) {
	enc, err := encodeInput(in)
	if err != nil {
		return store.UpdateSourceParams{}, err
	}
	contextColumns, err := contextColumnsOf(in)
	if err != nil {
		return store.UpdateSourceParams{}, err
	}
	return store.UpdateSourceParams{
		ID:                   id,
		Slug:                 in.Slug,
		Name:                 in.Name,
		Description:          in.Description,
		TimeColumn:           in.TimeColumn,
		DateColumn:           in.DateColumn,
		SeverityColumn:       enc.severityColumn,
		SeverityRules:        enc.severityRules,
		Columns:              enc.columns,
		DefaultChosenColumns: enc.defaultChosenColumns,
		ExecuteQueryOnOpen:   in.ExecuteQueryOnOpen,
		ContextColumns:       contextColumns,
		ConnectionID:         &connectionID,
		Data:                 enc.data,
	}, nil
}

func kindDefaults(in ValidatedInput) (severityColumn string, defaultChosenColumns []string) {
	severityColumn = in.SeverityColumn
	defaultChosen := in.DefaultChosenColumns
	if _, fixed := defaultChosenByKind[in.Kind]; fixed && severityColumn == "" {
		severityColumn = fixedSeverityColumn
	}
	return severityColumn, defaultChosen
}

const (
	fixedTimeColumn     = "time"
	fixedSeverityColumn = "severity"
)

var defaultChosenByKind = map[string][]string{
	"docker":     {"stream", "container_name", "body"},
	"kubernetes": {"pod", "container", "body"},
}

func fixedColumns(kind string) ([]Column, bool) {
	schema, ok := datasources.FixedSchemaOf(kind)
	if !ok {
		return nil, false
	}
	out := make([]Column, 0, len(schema))
	for _, c := range schema {
		out = append(out, Column{
			Name:         c.Name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JSONString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Values:       splitList(c.Values),
			Description:  c.Description,
		})
	}
	return out, true
}

func fitFixedSchema(in Input) (Input, FieldErrors) {
	if _, ok := fixedColumns(in.Kind); !ok {
		return applyColumnDescriptions(in)
	}
	columns, msg := alignFixedColumns(in.Kind, in.Columns, true)
	if msg != "" {
		return in, FieldErrors{"columns": msg}
	}
	in.Columns = columns
	if in.TimeColumn == "" {
		in.TimeColumn = fixedTimeColumn
	}
	if len(in.DefaultChosenColumns) == 0 {
		in.DefaultChosenColumns = slices.Clone(defaultChosenByKind[in.Kind])
	}
	return applyColumnDescriptions(in)
}

func alignFixedColumns(kind string, cols []Column, strict bool) ([]Column, string) {
	fixed, ok := fixedColumns(kind)
	if !ok {
		return cols, ""
	}
	given := make(map[string]Column, len(cols))
	for _, c := range cols {
		given[c.Name] = c
	}
	out := make([]Column, 0, len(fixed))
	for _, f := range fixed {
		c, ok := given[f.Name]
		if !ok {
			out = append(out, f)
			continue
		}
		delete(given, f.Name)
		c.Type = f.Type
		if c.Values == nil {
			c.Values = []string{}
		}
		out = append(out, c)
	}
	if strict && len(given) > 0 {
		names := make([]string, 0, len(given))
		for name := range given {
			names = append(names, name)
		}
		slices.Sort(names)
		return nil, fmt.Sprintf("a %s source has no column %q: its columns are fixed", kind, names[0])
	}
	return out, ""
}

func defaultDescriptions(kind string) map[string]string {
	schema, ok := datasources.FixedSchemaOf(kind)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(schema))
	for _, c := range schema {
		out[c.Name] = c.Description
	}
	return out
}

func withDefaultDescriptions(kind string, cols []Column) []Column {
	schema, ok := datasources.FixedSchemaOf(kind)
	if !ok {
		return cols
	}
	byName := make(map[string]datasources.SchemaColumn, len(schema))
	for _, c := range schema {
		byName[c.Name] = c
	}
	for i := range cols {
		def := byName[cols[i].Name]
		if strings.TrimSpace(cols[i].Description) == "" {
			cols[i].Description = def.Description
		}
		if strings.TrimSpace(cols[i].DisplayName) == "" {
			cols[i].DisplayName = def.DisplayName
		}
	}
	return cols
}

func applyColumnDescriptions(in Input) (Input, FieldErrors) {
	if in.ColumnDescriptions == nil {
		return in, nil
	}
	defaults := defaultDescriptions(in.Kind)
	if defaults == nil {
		return in, FieldErrors{"column_descriptions": "only Docker and Kubernetes sources take column descriptions; set the description on the column"}
	}
	for name, text := range in.ColumnDescriptions {
		if _, ok := defaults[name]; !ok {
			return in, FieldErrors{"column_descriptions": fmt.Sprintf("a %s source has no column %q", in.Kind, name)}
		}
		if utf8.RuneCountInString(strings.TrimSpace(text)) > MaxColumnDescription {
			return in, FieldErrors{"column_descriptions": fmt.Sprintf("column %q: description is longer than %d characters", name, MaxColumnDescription)}
		}
	}
	cols := make([]Column, len(in.Columns))
	for i, c := range in.Columns {
		c.Description = strings.TrimSpace(in.ColumnDescriptions[c.Name])
		cols[i] = c
	}
	in.Columns = withDefaultDescriptions(in.Kind, cols)
	return in, nil
}
