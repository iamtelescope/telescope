package datasources

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
	chgen "github.com/iamtelescope/flyql/golang/v2/generators/clickhouse"
	srgen "github.com/iamtelescope/flyql/golang/v2/generators/starrocks"
	"github.com/iamtelescope/flyql/golang/v2/literal"
	flytrans "github.com/iamtelescope/flyql/golang/v2/transformers"

	"github.com/iamtelescope/telescope/internal/domain/datasources/renderers"
	"github.com/iamtelescope/telescope/internal/domain/datasources/transformers"
)

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

const (
	FieldQuery    = "query"
	FieldColumns  = "columns"
	FieldGroupBy  = "group_by"
	FieldRawQuery = "raw_query"
)

const (
	CodeParseError            = "parse_error"
	CodeBuildFailed           = "build_failed"
	CodeGroupColumnCount      = "group_column_count"
	CodeGroupColumnTransform  = "group_column_transform"
	CodeGroupColumnNotAllowed = "group_column_not_allowed"
	CodeInvalidRegexp         = "invalid_regexp"
	CodeRawQueryNotChecked    = "raw_query_not_checked"
	CodeRawQueryNotSupported  = "raw_query_not_supported"
	CodeRawQueryNotPermitted  = "raw_query_not_permitted"
	CodeSourceColumnsUnusable = "source_columns_unusable"
)

type TextRange struct {
	Start int
	End   int
}

type Diagnostic struct {
	Field    string
	Code     string
	Message  string
	Severity Severity
	Range    *TextRange
}

type QueryCheck struct {
	Query    string
	Columns  string
	GroupBy  string
	RawQuery string
}

type ReadChecker interface {
	CheckRead(src SourceContext, in ReadInput) (FieldErrors, error)
}

type InvalidQueryError struct {
	Diagnostics []Diagnostic
}

func (e *InvalidQueryError) Error() string {
	parts := make([]string, 0, len(e.Diagnostics))
	for _, d := range e.Diagnostics {
		parts = append(parts, d.Field+": "+d.Message)
	}
	return "invalid query: " + strings.Join(parts, "; ")
}

func HasErrors(diags []Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == SeverityError {
			return true
		}
	}
	return false
}

func Errors(diags []Diagnostic) []Diagnostic {
	var out []Diagnostic
	for _, d := range diags {
		if d.Severity == SeverityError {
			out = append(out, d)
		}
	}
	return out
}

func Diagnose(ds DataSource, src SourceContext, in QueryCheck) []Diagnostic {
	schema, err := FlyQLSchema(src.Kind, src.Columns)
	if err != nil {
		return []Diagnostic{{Field: FieldQuery, Code: CodeSourceColumnsUnusable, Severity: SeverityError, Message: err.Error()}}
	}
	var out []Diagnostic
	out = append(out, diagnoseQuery(in.Query, schema)...)
	out = append(out, diagnoseColumns(FieldColumns, in.Columns, schema)...)
	group := diagnoseGroupBy(in.GroupBy, schema)
	if !HasErrors(group) {
		group = append(group, diagnoseGroupAllowed(in.GroupBy, src)...)
	}
	out = append(out, group...)
	if !HasErrors(out) {
		if checker, ok := ds.(ReadChecker); ok {
			fe, err := checker.CheckRead(src, ReadInput{Query: in.Query, Columns: in.Columns, GroupBy: in.GroupBy})
			if err != nil {
				fe = FieldErrors{FieldQuery: err.Error()}
			}
			out = append(out, buildDiagnostics(fe)...)
		}
	}
	return append(out, diagnoseRawQuery(src, in.RawQuery)...)
}

func diagnoseQuery(text string, schema *flyql.ColumnSchema) []Diagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	res, err := flyql.Parse(text)
	if err != nil {
		return []Diagnostic{parseDiagnostic(FieldQuery, err)}
	}
	if res.Root == nil {
		return nil
	}
	diags := flyql.Diagnose(res.Root, schema, flytrans.DefaultRegistry(), flyql.DiagnoseOptions{SkipRegexCheck: true})
	return append(fromFlyQL(FieldQuery, diags), diagnoseRegexps(res.Root)...)
}

func diagnoseRegexps(n *flyql.Node) []Diagnostic {
	if n == nil {
		return nil
	}
	var out []Diagnostic
	if e := n.Expression; e != nil && (e.Operator == flyql.OpRegex || e.Operator == flyql.OpNotRegex) && e.ValueType == literal.String {
		if pattern, ok := e.Value.(string); ok {
			if _, err := regexp.Compile(pattern); err != nil {
				d := Diagnostic{Field: FieldQuery, Code: CodeInvalidRegexp, Severity: SeverityError,
					Message: "The regular expression is not valid: " + strings.TrimPrefix(err.Error(), "error parsing regexp: ")}
				if e.ValueRange != nil {
					d.Range = &TextRange{Start: e.ValueRange.Start, End: e.ValueRange.End}
				}
				out = append(out, d)
			}
		}
	}
	return append(append(out, diagnoseRegexps(n.Left)...), diagnoseRegexps(n.Right)...)
}

func parseColumns(field, text string) ([]flycols.ParsedColumn, []Diagnostic) {
	parsed, err := flycols.Parse(text, flycols.Capabilities{Transformers: true, Renderers: true})
	if err != nil {
		return nil, []Diagnostic{parseDiagnostic(field, err)}
	}
	return parsed, nil
}

func diagnoseColumns(field, text string, schema *flyql.ColumnSchema) []Diagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parsed, diags := parseColumns(field, text)
	if diags != nil {
		return diags
	}
	return fromFlyQL(field, flycols.DiagnoseWithOptions(parsed, schema, flycols.DiagnoseOptions{
		TransformerRegistry: transformers.Registry(),
		RendererRegistry:    renderers.Registry(),
	}))
}

func diagnoseGroupBy(text string, schema *flyql.ColumnSchema) []Diagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parsed, diags := parseColumns(FieldGroupBy, text)
	if diags != nil {
		return diags
	}
	if len(parsed) != 1 {
		return []Diagnostic{{Field: FieldGroupBy, Code: CodeGroupColumnCount, Severity: SeverityError, Message: "Set one column."}}
	}
	if len(parsed[0].Transformers) > 0 || len(parsed[0].Renderers) > 0 {
		return []Diagnostic{{Field: FieldGroupBy, Code: CodeGroupColumnTransform, Severity: SeverityError, Message: "Transformers and renderers are not allowed in the group column."}}
	}
	return diagnoseColumns(FieldGroupBy, text, schema)
}

func diagnoseGroupAllowed(text string, src SourceContext) []Diagnostic {
	segments := GroupSegments(text)
	if len(segments) == 0 {
		return nil
	}
	root := segments[0]
	if root == src.SeverityColumn {
		return nil
	}
	var stored map[string]struct {
		GroupBy bool `json:"group_by"`
	}
	if len(src.Columns) > 0 {
		_ = json.Unmarshal(src.Columns, &stored)
	}
	if stored[root].GroupBy {
		return nil
	}
	allowed := make([]string, 0, len(stored))
	for name, c := range stored {
		if c.GroupBy {
			allowed = append(allowed, name)
		}
	}
	if src.SeverityColumn != "" && !stored[src.SeverityColumn].GroupBy {
		allowed = append(allowed, src.SeverityColumn)
	}
	sort.Strings(allowed)
	msg := fmt.Sprintf("The column %s is not allowed as a group column. ", root)
	if len(allowed) == 0 {
		msg += "This source allows no column: the setting group_by of a column allows it."
	} else {
		msg += "This source allows: " + strings.Join(allowed, ", ") + "."
	}
	return []Diagnostic{{Field: FieldGroupBy, Code: CodeGroupColumnNotAllowed, Severity: SeverityError, Message: msg}}
}

func diagnoseRawQuery(src SourceContext, text string) []Diagnostic {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	switch {
	case !src.SupportRawQuery:
		return []Diagnostic{{Field: FieldRawQuery, Code: CodeRawQueryNotSupported, Severity: SeverityError, Message: "This source does not support raw queries."}}
	case !src.HasRawQueryPerm:
		return []Diagnostic{{Field: FieldRawQuery, Code: CodeRawQueryNotPermitted, Severity: SeverityError, Message: "You have no permission to use raw queries on this source."}}
	}
	return []Diagnostic{{Field: FieldRawQuery, Code: CodeRawQueryNotChecked, Severity: SeverityWarning, Message: "The raw query goes to the source as it is; it is not checked."}}
}

func parseDiagnostic(field string, err error) Diagnostic {
	d := Diagnostic{Field: field, Code: CodeParseError, Severity: SeverityError, Message: err.Error()}
	var pe *flyql.ParseError
	var ce *flycols.ParserError
	switch {
	case errors.As(err, &pe):
		d.Message = pe.Message
		d.Range = &TextRange{Start: pe.Range.Start, End: pe.Range.End}
	case errors.As(err, &ce):
		d.Message = ce.Message
		d.Range = &TextRange{Start: ce.Range.Start, End: ce.Range.End}
	}
	return d
}

func fromFlyQL(field string, diags []flyql.Diagnostic) []Diagnostic {
	out := make([]Diagnostic, 0, len(diags))
	for _, d := range diags {
		sev := SeverityError
		if d.Severity == flyql.SeverityWarning {
			sev = SeverityWarning
		}
		out = append(out, Diagnostic{
			Field:    field,
			Code:     d.Code,
			Message:  d.Message,
			Severity: sev,
			Range:    &TextRange{Start: d.Range.Start, End: d.Range.End},
		})
	}
	return out
}

func buildDiagnostics(fe FieldErrors) []Diagnostic {
	fields := make([]string, 0, len(fe))
	for f := range fe {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	out := make([]Diagnostic, 0, len(fields))
	for _, f := range fields {
		out = append(out, Diagnostic{Field: f, Code: CodeBuildFailed, Severity: SeverityError, Message: fe[f]})
	}
	return out
}

func FlyQLSchema(kind string, raw json.RawMessage) (*flyql.ColumnSchema, error) {
	cols := map[string]*flyql.Column{}
	if len(raw) > 0 && string(raw) != "null" {
		var stored map[string]struct {
			Type       string          `json:"type"`
			JSONString bool            `json:"jsonstring"`
			Values     json.RawMessage `json:"values"`
		}
		if err := json.Unmarshal(raw, &stored); err != nil {
			return nil, fmt.Errorf("The source's columns cannot be read: %w", err)
		}
		for name, c := range stored {
			col := flyql.NewColumn(name, flyqlType(kind, c.Type, c.JSONString))
			col.Values = columnValues(c.Values)
			cols[name] = &col
		}
	}
	return flyql.NewColumnSchema(cols), nil
}

func flyqlType(kind, typ string, jsonString bool) flyql.Type {
	switch {
	case jsonString:
		return flyql.TypeJSONString
	case kind == "clickhouse":
		return chgen.NormalizeClickHouseType(typ)
	case kind == "starrocks":
		return srgen.NormalizeStarRocksType(typ)
	}
	return flyql.Type(typ)
}

func columnValues(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var list []any
	if err := json.Unmarshal(raw, &list); err == nil {
		out := make([]string, 0, len(list))
		for _, v := range list {
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}
