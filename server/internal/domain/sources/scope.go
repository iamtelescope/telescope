package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	TypeLogs    = "logs"
	TypeGeneric = "generic"

	ScopeValuesSource = "source"
	ScopeValuesList   = "list"
	ScopeValuesAny    = "any"

	maxScopeFields      = 10
	maxScopeValues      = 1000
	maxScopeValueLength = 1024
	scopeValuesLimit    = 100
)

var scopeKinds = []string{"clickhouse", "starrocks"}

const UsedByScopeMessage = "another source takes its scope values from this source: remove that link first"

const scopeSourceNotFoundMessage = "source not found or you have no permission to use it"

const NotLogsMessage = "This source has the type generic: it gives values to the scope of other sources, and it cannot be read as logs."

var ErrNotLogs = errors.New("sources: the source does not hold logs")

type ScopeField struct {
	Column       string   `json:"column"`
	Required     bool     `json:"required"`
	Values       string   `json:"values"`
	List         []string `json:"list,omitempty"`
	Source       string   `json:"source,omitempty"`
	SourceColumn string   `json:"source_column,omitempty"`
	SourceFilter string   `json:"source_filter,omitempty"`
	SourceCase   string   `json:"source_case,omitempty"`
	DependsOn    string   `json:"depends_on,omitempty"`
	AllowOther   bool     `json:"allow_other,omitempty"`
}

func (f ScopeField) Describe() string {
	out := "The values of the column " + f.Column + " to read, separated by commas; a comma inside a value is written as \\,."
	if f.Required {
		out += " Required: a read without it is refused."
	} else {
		out += " All values when it is not given."
	}
	if f.Values == ScopeValuesList {
		out += " One or more of: " + strings.Join(f.List, ", ") + "."
		if f.AllowOther {
			out += " Other values are taken too."
		}
	}
	return out
}

func (f ScopeField) sameLink(o ScopeField) bool {
	return f.Values == o.Values && f.Source == o.Source && f.SourceColumn == o.SourceColumn && f.SourceFilter == o.SourceFilter
}

type ScopeValuesRequest struct {
	Field    string
	Search   string
	Selected map[string]any
}

type storedScope struct {
	Scope []ScopeField `json:"scope"`
}

func decodeScope(row store.Source) ([]ScopeField, error) {
	if !slices.Contains(scopeKinds, row.Kind) || len(row.ContextColumns) == 0 {
		return nil, nil
	}
	var stored storedScope
	if err := json.Unmarshal(row.ContextColumns, &stored); err != nil {
		return nil, fmt.Errorf("source.context_columns: %w", err)
	}
	return stored.Scope, nil
}

func contextColumnsOf(in ValidatedInput) (json.RawMessage, error) {
	switch in.Kind {
	case "docker":
		return json.RawMessage(`{"container":{}}`), nil
	case "kubernetes":
		return json.RawMessage(`{"contexts":[],"namespaces":[],"workloads":[],"containers":[],"scope":[],"pods_flyql_filter":""}`), nil
	}
	if len(in.Scope) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return json.Marshal(storedScope{Scope: in.Scope})
}

func scopeFilters(scope []ScopeField) []datasources.ScopeFilter {
	out := make([]datasources.ScopeFilter, len(scope))
	for i, f := range scope {
		out[i].Column = f.Column
	}
	return out
}

func validateType(kind, sourceType string) string {
	switch sourceType {
	case TypeLogs:
		return ""
	case TypeGeneric:
		if !slices.Contains(scopeKinds, kind) {
			return "Only a ClickHouse or StarRocks source can have the type generic"
		}
		return ""
	}
	return "type must be 'logs' or 'generic'"
}

func validateScope(kind, sourceType string, in Input, columns map[string]Column) ([]ScopeField, string) {
	if len(in.Scope) == 0 {
		return []ScopeField{}, ""
	}
	if !slices.Contains(scopeKinds, kind) || sourceType != TypeLogs {
		return nil, "Only a ClickHouse or StarRocks source of the type logs can have scope fields"
	}
	if len(in.Scope) > maxScopeFields {
		return nil, fmt.Sprintf("A source can have at most %d scope fields", maxScopeFields)
	}
	out := make([]ScopeField, 0, len(in.Scope))
	for _, f := range in.Scope {
		if f.Column == "" {
			return nil, "Each scope field needs a column"
		}
		if _, ok := columns[f.Column]; !ok && columns != nil {
			return nil, fmt.Sprintf("column %s was not found in columns list", f.Column)
		}
		if f.Column == in.TimeColumn || f.Column == in.DateColumn {
			return nil, fmt.Sprintf("%s: the time range sets this column", f.Column)
		}
		if slices.ContainsFunc(out, func(o ScopeField) bool { return o.Column == f.Column }) {
			return nil, fmt.Sprintf("%s is in the scope more than once", f.Column)
		}
		clean := ScopeField{Column: f.Column, Required: f.Required, Values: f.Values, AllowOther: f.AllowOther && f.Values != ScopeValuesAny}
		switch f.Values {
		case ScopeValuesAny:
		case ScopeValuesList:
			for _, v := range f.List {
				if v = strings.TrimSpace(v); v != "" && !slices.Contains(clean.List, v) {
					clean.List = append(clean.List, v)
				}
			}
			if len(clean.List) == 0 || len(clean.List) > maxScopeValues {
				return nil, fmt.Sprintf("%s: the list needs from 1 to %d values", f.Column, maxScopeValues)
			}
		case ScopeValuesSource:
			if f.Source == "" || f.SourceColumn == "" {
				return nil, fmt.Sprintf("%s: choose a source and its column for the values", f.Column)
			}
			if f.SourceCase != "" && f.SourceCase != datasources.CaseLower && f.SourceCase != datasources.CaseUpper {
				return nil, fmt.Sprintf("%s: source_case must be 'lower', 'upper' or empty", f.Column)
			}
			clean.Source, clean.SourceColumn, clean.SourceFilter = f.Source, f.SourceColumn, strings.TrimSpace(f.SourceFilter)
			clean.SourceCase = f.SourceCase
		default:
			return nil, fmt.Sprintf("%s: values must be 'source', 'list' or 'any'", f.Column)
		}
		if f.DependsOn != "" {
			parent := slices.IndexFunc(out, func(o ScopeField) bool { return o.Column == f.DependsOn })
			if parent < 0 || clean.Source == "" || out[parent].Source != clean.Source {
				return nil, fmt.Sprintf("%s: it can depend only on a field above it that takes its values from the same source", f.Column)
			}
			clean.DependsOn = f.DependsOn
		}
		out = append(out, clean)
	}
	return out, ""
}

func (svc *service) checkScopeLinks(ctx context.Context, tx store.Store, u model.Principal, scope, current []ScopeField) (FieldErrors, error) {
	for _, f := range scope {
		if f.Values != ScopeValuesSource || slices.ContainsFunc(current, f.sameLink) {
			continue
		}
		refuse := func(msg string) (FieldErrors, error) {
			return FieldErrors{"scope": f.Column + ": " + msg}, nil
		}
		found, err := tx.GetSourceBySlug(ctx, f.Source)
		if errors.Is(err, store.ErrNotFound) {
			return refuse(scopeSourceNotFoundMessage)
		} else if err != nil {
			return nil, err
		}
		perms, err := rbac.SourcePermissionsFor(ctx, tx, u, found.ID)
		if err != nil {
			return nil, err
		}
		if !contains(perms, rbac.PermSourceRead) || !contains(perms, rbac.PermSourceUse) {
			return refuse(scopeSourceNotFoundMessage)
		}
		row, err := tx.GetSourceForUpdate(ctx, found.ID)
		if errors.Is(err, store.ErrNotFound) {
			return refuse(scopeSourceNotFoundMessage)
		} else if err != nil {
			return nil, err
		}
		if row.Type != TypeGeneric {
			return refuse("the values come only from a source of the type generic")
		}
		columns, err := decodeStoredColumns(row.Columns)
		if err != nil {
			return nil, err
		}
		if !slices.ContainsFunc(columns, func(c Column) bool { return c.Name == f.SourceColumn }) {
			return refuse(fmt.Sprintf("the source %s has no column %q", f.Source, f.SourceColumn))
		}
		ds, err := datasources.Get(row.Kind)
		if err != nil {
			return nil, err
		}
		src := datasources.SourceContext{ID: row.ID, Slug: row.Slug, Kind: row.Kind, Columns: row.Columns}
		if errs := datasources.Errors(datasources.Diagnose(ds, src, datasources.QueryCheck{Query: f.SourceFilter})); len(errs) > 0 {
			return refuse("the filter is not valid: " + errs[0].Message)
		}
	}
	return nil, nil
}

func savedViewWarnings(ctx context.Context, tx store.Store, sourceID int64, scope, current []ScopeField) ([]string, error) {
	added := slices.DeleteFunc(slices.Clone(scope), func(f ScopeField) bool {
		return slices.ContainsFunc(current, func(o ScopeField) bool { return o.Column == f.Column })
	})
	if len(added) == 0 {
		return nil, nil
	}
	queries, err := tx.ListSavedViewQueries(ctx, sourceID)
	if err != nil {
		return nil, err
	}
	return describeBrokenViews(queries, scopeFilters(added)), nil
}

func describeBrokenViews(queries []string, added []datasources.ScopeFilter) []string {
	views, columns := 0, []string{}
	for _, query := range queries {
		used := datasources.UsedScopeColumns(query, added)
		if len(used) > 0 {
			views++
			columns = append(columns, used...)
		}
	}
	if views == 0 {
		return nil
	}
	slices.Sort(columns)
	names := strings.Join(slices.Compact(columns), ", ")
	if views == 1 {
		return []string{fmt.Sprintf("1 saved view of this source uses %s in its query and no longer works: such a column is chosen in the scope.", names)}
	}
	return []string{fmt.Sprintf("%d saved views of this source use %s in their queries and no longer work: such a column is chosen in the scope.", views, names)}
}

func splitScopeText(text string) []string {
	out := []string{}
	var value strings.Builder
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\\' && i+1 < len(text) && (text[i+1] == ',' || text[i+1] == '\\'):
			i++
			value.WriteByte(text[i])
		case text[i] == ',':
			out = append(out, value.String())
			value.Reset()
		default:
			value.WriteByte(text[i])
		}
	}
	return append(out, value.String())
}

func scopeValues(given any) ([]string, string) {
	var raw []string
	switch v := given.(type) {
	case nil:
	case string:
		raw = splitScopeText(v)
	case []string:
		raw = v
	case []any:
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, "the values must be strings"
			}
			raw = append(raw, s)
		}
	default:
		return nil, "the values must be a string or a list of strings"
	}
	out := []string{}
	for _, v := range raw {
		v = strings.TrimSpace(v)
		if v == "" || slices.Contains(out, v) {
			continue
		}
		if len(v) > maxScopeValueLength || !utf8.ValidString(v) {
			return nil, "a value is too long or is not valid text"
		}
		out = append(out, v)
	}
	if len(out) > maxScopeValues {
		return nil, fmt.Sprintf("at most %d values", maxScopeValues)
	}
	return out, ""
}

func bindScope(t *fetchTarget, given map[string]any, fe map[string]string) map[string]string {
	if len(t.scope) == 0 {
		return fe
	}
	problems := []string{}
	filters := scopeFilters(t.scope)
	names := make([]string, len(t.scope))
	missing := []string{}
	for i, f := range t.scope {
		names[i] = f.Column
		values, msg := scopeValues(given[f.Column])
		if msg == "" && f.Values == ScopeValuesList && !f.AllowOther {
			for _, v := range values {
				if !slices.Contains(f.List, v) {
					msg = fmt.Sprintf("%q is not in the list of values", v)
					break
				}
			}
		}
		if msg != "" {
			problems = append(problems, f.Column+": "+msg+".")
			continue
		}
		if f.Required && len(values) == 0 {
			missing = append(missing, f.Column)
		}
		filters[i].Values = values
	}
	for _, name := range slices.Sorted(maps.Keys(given)) {
		if !slices.Contains(names, name) {
			problems = append(problems, fmt.Sprintf("Unknown scope field: %s. This source has: %s.", name, strings.Join(names, ", ")))
		}
	}
	if len(missing) > 0 {
		problems = append(problems, "This source requires a value for: "+strings.Join(missing, ", ")+".")
	}
	if len(problems) > 0 {
		if fe == nil {
			fe = map[string]string{}
		}
		fe["context_columns"] = strings.Join(problems, " ")
		return fe
	}
	t.src.Scope = filters
	return fe
}

func bindBodyScope(t *fetchTarget, body []byte) (map[string]string, error) {
	if len(t.scope) == 0 {
		return nil, nil
	}
	var in struct {
		ContextColumns map[string]any `json:"context_columns"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return nil, &DataSourceError{Err: fmt.Errorf("invalid request body: %w", err)}
	}
	return bindScope(t, in.ContextColumns, nil), nil
}

func parentFilters(scope []ScopeField, f ScopeField, selected map[string]any) ([]datasources.ScopeFilter, string) {
	out := []datasources.ScopeFilter{}
	for name := f.DependsOn; name != ""; {
		i := slices.IndexFunc(scope, func(o ScopeField) bool { return o.Column == name })
		if i < 0 {
			break
		}
		values, msg := scopeValues(selected[name])
		if msg != "" {
			return nil, name + ": " + msg
		}
		if len(values) > 0 {
			out = append(out, datasources.ScopeFilter{Column: scope[i].SourceColumn, Case: scope[i].SourceCase, Values: values})
		}
		name = scope[i].DependsOn
	}
	return out, ""
}

func (svc *service) ScopeValues(ctx context.Context, u model.Principal, slug string, req ScopeValuesRequest) (datasources.DistinctResult, map[string]string, error) {
	none := datasources.DistinctResult{Items: []string{}}
	row, _, _, err := svc.ResolveForFetch(ctx, u, slug)
	if err != nil {
		return none, nil, err
	}
	scope, err := decodeScope(row)
	if err != nil {
		return none, nil, err
	}
	i := slices.IndexFunc(scope, func(f ScopeField) bool { return f.Column == req.Field })
	if i < 0 {
		return none, map[string]string{"field": "This source has no such scope field."}, nil
	}
	if len(req.Search) > maxScopeValueLength || !utf8.ValidString(req.Search) {
		return none, map[string]string{"search": "The text is too long or is not valid."}, nil
	}
	field := scope[i]
	switch field.Values {
	case ScopeValuesAny:
		return none, nil, nil
	case ScopeValuesList:
		for _, v := range field.List {
			if strings.Contains(strings.ToLower(v), strings.ToLower(req.Search)) {
				none.Items = append(none.Items, v)
			}
		}
		none.Total = len(none.Items)
		return none, nil, nil
	}
	parents, msg := parentFilters(scope, field, req.Selected)
	if msg != "" {
		return none, map[string]string{"selected": msg}, nil
	}

	t, err := svc.scopeTarget(ctx, field.Source)
	if err != nil {
		return none, nil, err
	}
	reader, ok := t.ds.(datasources.DistinctValuesReader)
	if !ok {
		return none, nil, &UnsupportedKindError{Kind: t.src.Kind}
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationAutocomplete, 0)
	if err != nil || fe != nil {
		return none, fe, err
	}
	defer run.end()
	res, fe, err := reader.DistinctValues(run.ctx, t.src, t.connData, datasources.DistinctQuery{
		Column: field.SourceColumn, Case: field.SourceCase, Filter: field.SourceFilter, Scope: parents, Search: req.Search, Limit: scopeValuesLimit,
	})
	if err != nil {
		return none, nil, run.fail(err)
	}
	if len(fe) > 0 {
		run.invalid()
		return none, fe, nil
	}
	return res, nil, nil
}

func (svc *service) scopeTarget(ctx context.Context, slug string) (fetchTarget, error) {
	gone := &DataSourceError{Err: errors.New("The source of the scope values is not available: check the scope settings of this source.")}
	row, err := svc.store.GetSourceBySlug(ctx, slug)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (row.Type != TypeGeneric || row.ConnectionID == nil)) {
		return fetchTarget{}, gone
	} else if err != nil {
		return fetchTarget{}, err
	}
	conn, err := svc.store.GetConnection(ctx, *row.ConnectionID)
	if errors.Is(err, store.ErrNotFound) {
		return fetchTarget{}, gone
	} else if err != nil {
		return fetchTarget{}, err
	}
	return svc.target(ctx, row, conn, nil)
}
