package grpcapi

import (
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

var sourceTopPaths = map[string]string{
	"name":                  "name",
	"slug":                  "slug",
	"description":           "description",
	"connection":            "connection",
	"execute_query_on_open": "execute_query_on_open",
	"kind":                  "",
	"type":                  "type",
}

var sourceBranchPaths = map[string]string{
	"data":                   "",
	"columns":                "columns",
	"time_column":            "time_column",
	"date_column":            "date_column",
	"severity_column":        "severity_column",
	"severity_rules":         "severity_rules",
	"default_chosen_columns": "default_chosen_columns",
	"column_descriptions":    "column_descriptions",
	"scope":                  "scope",
	"row_filter":             "row_filter",
}

func sourceFieldPath(field, kind string) func(string) string {
	return func(key string) string {
		if p, ok := sourceTopPaths[key]; ok {
			if p == "" {
				return field
			}
			return field + "." + p
		}
		p, ok := sourceBranchPaths[key]
		switch {
		case !ok:
			return key
		case kind == "":
			return field
		case p == "":
			return field + "." + kind
		}
		return field + "." + kind + "." + p
	}
}

var extractTypesToProto = map[string]telescopev1.SeverityExtractRuleType{
	"json":  telescopev1.SeverityExtractRuleType_SEVERITY_EXTRACT_RULE_TYPE_JSON,
	"regex": telescopev1.SeverityExtractRuleType_SEVERITY_EXTRACT_RULE_TYPE_REGEX,
}

func extractTypeFromProto(t telescopev1.SeverityExtractRuleType) string {
	for k, v := range extractTypesToProto {
		if v == t {
			return k
		}
	}
	return ""
}

func columnsToProto(cols []sourcesdomain.Column) []*telescopev1.Column {
	out := make([]*telescopev1.Column, 0, len(cols))
	for _, c := range cols {
		out = append(out, &telescopev1.Column{
			Name:         c.Name,
			DisplayName:  c.DisplayName,
			Type:         c.Type,
			Autocomplete: c.Autocomplete,
			Suggest:      c.Suggest,
			JsonString:   c.JSONString,
			GroupBy:      c.GroupBy,
			Facet:        c.Facet,
			Values:       c.Values,
			Description:  c.Description,
		})
	}
	return out
}

func descriptionsFromProto(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func columnDescriptions(cols []sourcesdomain.Column) map[string]string {
	out := make(map[string]string, len(cols))
	for _, c := range cols {
		out[c.Name] = c.Description
	}
	return out
}

func columnsFromProto(cols []*telescopev1.Column) []sourcesdomain.Column {
	if cols == nil {
		return nil
	}
	out := make([]sourcesdomain.Column, 0, len(cols))
	for _, c := range cols {
		out = append(out, sourcesdomain.Column{
			Name:         c.GetName(),
			DisplayName:  c.GetDisplayName(),
			Type:         c.GetType(),
			Autocomplete: c.GetAutocomplete(),
			Suggest:      c.GetSuggest(),
			JSONString:   c.GetJsonString(),
			GroupBy:      c.GetGroupBy(),
			Facet:        c.GetFacet(),
			Values:       c.GetValues(),
			Description:  c.GetDescription(),
		})
	}
	return out
}

func severityRulesToProto(r *sourcesdomain.SeverityRules) *telescopev1.SeverityRules {
	if r == nil {
		return nil
	}
	out := &telescopev1.SeverityRules{}
	for _, e := range r.Extract {
		out.Extract = append(out.Extract, &telescopev1.SeverityExtractRule{
			Type:            extractTypesToProto[e.Type],
			Path:            e.Path,
			Pattern:         e.Pattern,
			Group:           int32(e.Group),
			CaseInsensitive: e.CaseInsensitive,
		})
	}
	for _, m := range r.Remap {
		out.Remap = append(out.Remap, &telescopev1.SeverityRemapRule{
			Pattern:         m.Pattern,
			Value:           m.Value,
			CaseInsensitive: m.CaseInsensitive,
		})
	}
	return out
}

func severityRulesFromProto(r *telescopev1.SeverityRules) *sourcesdomain.SeverityRules {
	if r == nil {
		return nil
	}
	out := &sourcesdomain.SeverityRules{
		Extract: []sourcesdomain.SeverityExtractRule{},
		Remap:   []sourcesdomain.SeverityRemapRule{},
	}
	for _, e := range r.GetExtract() {
		out.Extract = append(out.Extract, sourcesdomain.SeverityExtractRule{
			Type:            extractTypeFromProto(e.GetType()),
			Path:            e.GetPath(),
			Pattern:         e.GetPattern(),
			Group:           int(e.GetGroup()),
			CaseInsensitive: e.GetCaseInsensitive(),
		})
	}
	for _, m := range r.GetRemap() {
		out.Remap = append(out.Remap, sourcesdomain.SeverityRemapRule{
			Pattern:         m.GetPattern(),
			Value:           m.GetValue(),
			CaseInsensitive: m.GetCaseInsensitive(),
		})
	}
	return out
}

var sourceTypesToProto = map[string]telescopev1.SourceType{
	sourcesdomain.TypeLogs:    telescopev1.SourceType_SOURCE_TYPE_LOGS,
	sourcesdomain.TypeGeneric: telescopev1.SourceType_SOURCE_TYPE_GENERIC,
}

func sourceTypeFromProto(t telescopev1.SourceType) string {
	if t == telescopev1.SourceType_SOURCE_TYPE_UNSPECIFIED {
		return ""
	}
	for k, v := range sourceTypesToProto {
		if v == t {
			return k
		}
	}
	return t.String()
}

var scopeCasesToProto = map[string]telescopev1.ScopeValueCase{
	"":                    telescopev1.ScopeValueCase_SCOPE_VALUE_CASE_UNSPECIFIED,
	datasources.CaseLower: telescopev1.ScopeValueCase_SCOPE_VALUE_CASE_LOWER,
	datasources.CaseUpper: telescopev1.ScopeValueCase_SCOPE_VALUE_CASE_UPPER,
}

func scopeCaseFromProto(c telescopev1.ScopeValueCase) string {
	for k, v := range scopeCasesToProto {
		if v == c {
			return k
		}
	}
	return c.String()
}

func scopeToProto(scope []sourcesdomain.ScopeField) []*telescopev1.ScopeField {
	out := make([]*telescopev1.ScopeField, 0, len(scope))
	for _, f := range scope {
		field := &telescopev1.ScopeField{Column: f.Column, Required: f.Required, DependsOn: f.DependsOn, AllowOtherValues: f.AllowOther}
		switch f.Values {
		case sourcesdomain.ScopeValuesList:
			field.Values = &telescopev1.ScopeField_List{List: &telescopev1.ScopeValueList{Values: f.List}}
		case sourcesdomain.ScopeValuesSource:
			field.Values = &telescopev1.ScopeField_Source{Source: &telescopev1.ScopeValueSource{
				Source: f.Source, Column: f.SourceColumn, Filter: f.SourceFilter,
				LetterCase: scopeCasesToProto[f.SourceCase],
			}}
		}
		out = append(out, field)
	}
	return out
}

func scopeFromProto(scope []*telescopev1.ScopeField) []sourcesdomain.ScopeField {
	out := make([]sourcesdomain.ScopeField, 0, len(scope))
	for _, f := range scope {
		field := sourcesdomain.ScopeField{
			Column: f.GetColumn(), Required: f.GetRequired(), DependsOn: f.GetDependsOn(), Values: sourcesdomain.ScopeValuesAny,
			AllowOther: f.GetAllowOtherValues(),
		}
		switch v := f.GetValues().(type) {
		case *telescopev1.ScopeField_List:
			field.Values, field.List = sourcesdomain.ScopeValuesList, v.List.GetValues()
		case *telescopev1.ScopeField_Source:
			field.Values = sourcesdomain.ScopeValuesSource
			field.Source, field.SourceColumn, field.SourceFilter = v.Source.GetSource(), v.Source.GetColumn(), v.Source.GetFilter()
			field.SourceCase = scopeCaseFromProto(v.Source.GetLetterCase())
		}
		out = append(out, field)
	}
	return out
}

func checkGraphWindow(s *telescopev1.Source) error {
	for branch, w := range map[string]*durationpb.Duration{
		"clickhouse": s.GetClickhouse().GetGraphWindow(),
		"starrocks":  s.GetStarrocks().GetGraphWindow(),
	} {
		if w != nil && (w.CheckValid() != nil || w.AsDuration() <= 0 || w.AsDuration()%time.Second != 0) {
			return invalidArgument(map[string]string{"source." + branch + ".graph_window": "must be a whole number of seconds, 60 or more"})
		}
	}
	return nil
}

func graphWindowToProto(seconds int) *durationpb.Duration {
	if seconds <= 0 {
		return nil
	}
	return durationpb.New(time.Duration(seconds) * time.Second)
}

func toProtoSource(s sourcesdomain.Source) *telescopev1.Source {
	execOnOpen := s.ExecuteQueryOnOpen
	out := &telescopev1.Source{
		Slug:               s.Slug,
		Uid:                s.UID,
		Name:               s.Name,
		Description:        s.Description,
		Kind:               kindToProto(s.Kind),
		Type:               sourceTypesToProto[s.Type],
		Columns:            columnsToProto(s.Columns),
		ExecuteQueryOnOpen: &execOnOpen,
		SupportRawQuery:    s.SupportRawQuery,
		Permissions:        sortedPermissions(s.Permissions),
		Etag:               s.Etag,
		Manager:            managerOut(s.ManagedBy),
	}
	if s.Connection != nil {
		out.Connection = s.Connection.Slug
	}
	if !s.CreatedAt.IsZero() {
		out.CreateTime = timestamppb.New(s.CreatedAt)
	}
	if !s.UpdatedAt.IsZero() {
		out.UpdateTime = timestamppb.New(s.UpdatedAt)
	}
	switch d := s.Data.(type) {
	case *sourcesdomain.ClickhouseData:
		out.Config = &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
			Database:             d.Database,
			Table:                d.Table,
			Settings:             d.Settings,
			Columns:              columnsToProto(s.Columns),
			TimeColumn:           s.TimeColumn,
			DateColumn:           s.DateColumn,
			SeverityColumn:       s.SeverityColumn,
			DefaultChosenColumns: s.DefaultChosenColumns,
			Scope:                scopeToProto(s.Scope),
			GraphWindow:          graphWindowToProto(d.GraphWindowSeconds),
			GraphParallelQueries: int32(d.GraphParallelQueries),
			OrderBy:              d.OrderBy,
			RowFilter:            d.RowFilter,
		}}
	case *sourcesdomain.StarrocksData:
		out.Config = &telescopev1.Source_Starrocks{Starrocks: &telescopev1.StarRocksSource{
			Catalog:              d.Catalog,
			Database:             d.Database,
			Table:                d.Table,
			Settings:             d.Settings,
			Columns:              columnsToProto(s.Columns),
			TimeColumn:           s.TimeColumn,
			DateColumn:           s.DateColumn,
			SeverityColumn:       s.SeverityColumn,
			DefaultChosenColumns: s.DefaultChosenColumns,
			Scope:                scopeToProto(s.Scope),
			GraphWindow:          graphWindowToProto(d.GraphWindowSeconds),
			GraphParallelQueries: int32(d.GraphParallelQueries),
			OrderBy:              d.OrderBy,
			RowFilter:            d.RowFilter,
		}}
	case *sourcesdomain.DockerData:
		out.Config = &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
			DefaultChosenColumns: s.DefaultChosenColumns,
			SeverityRules:        severityRulesToProto(s.SeverityRules),
			ColumnDescriptions:   columnDescriptions(s.Columns),
			RowFilter:            d.RowFilter,
		}}
	case *sourcesdomain.KubernetesData:
		out.Config = &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{
			Namespace:              d.Namespace,
			NamespaceLabelSelector: d.NamespaceLabelSelector,
			NamespaceFieldSelector: d.NamespaceFieldSelector,
			PodLabelSelector:       d.PodLabelSelector,
			PodFieldSelector:       d.PodFieldSelector,
			MaxStreams:             int32(d.MaxStreams),
			DefaultChosenColumns:   s.DefaultChosenColumns,
			SeverityRules:          severityRulesToProto(s.SeverityRules),
			ColumnDescriptions:     columnDescriptions(s.Columns),
			RowFilter:              d.RowFilter,
		}}
	}
	return out
}

func sourceKindOf(s *telescopev1.Source) string {
	switch s.GetConfig().(type) {
	case *telescopev1.Source_Clickhouse:
		return "clickhouse"
	case *telescopev1.Source_Starrocks:
		return "starrocks"
	case *telescopev1.Source_Docker:
		return "docker"
	case *telescopev1.Source_Kubernetes:
		return "kubernetes"
	}
	return ""
}

var sourceBranchTop = map[string]bool{
	"columns": true, "time_column": true, "date_column": true, "severity_column": true,
	"default_chosen_columns": true, "severity_rules": true, "column_descriptions": true, "scope": true,
}

var sourceDataPaths = map[string]string{"graph_window": "graph_window_seconds"}

func sourcePatchMask(m mask) patch.Mask {
	var paths []string
	for _, p := range m {
		branch, field, nested := strings.Cut(p, ".")
		switch branch {
		case "clickhouse", "starrocks", "docker", "kubernetes":
		default:
			paths = append(paths, p)
			continue
		}
		if !nested {
			paths = append(paths, "data")
			for f := range sourceBranchTop {
				paths = append(paths, f)
			}
			continue
		}
		top, _, _ := strings.Cut(field, ".")
		if sourceBranchTop[top] {
			paths = append(paths, field)
			continue
		}
		if renamed, ok := sourceDataPaths[field]; ok {
			field = renamed
		}
		paths = append(paths, "data."+field)
	}
	return patch.Of(paths...)
}

func fromProtoSource(s *telescopev1.Source, stored *sourcesdomain.Source) sourcesdomain.Input {
	if s == nil {
		s = &telescopev1.Source{}
	}
	severityColumn := ""
	in := sourcesdomain.Input{
		Kind:               sourceKindOf(s),
		Type:               sourceTypeFromProto(s.GetType()),
		Slug:               s.GetSlug(),
		Name:               s.GetName(),
		Description:        s.GetDescription(),
		SeverityColumn:     &severityColumn,
		ExecuteQueryOnOpen: s.ExecuteQueryOnOpen,
		Connection:         s.GetConnection(),
	}
	switch cfg := s.GetConfig().(type) {
	case *telescopev1.Source_Clickhouse:
		d := cfg.Clickhouse
		in.Data = &sourcesdomain.ClickhouseData{
			Database: d.GetDatabase(), Table: d.GetTable(), Settings: d.GetSettings(),
			GraphWindowSeconds:   int(d.GetGraphWindow().AsDuration() / time.Second),
			GraphParallelQueries: int(d.GetGraphParallelQueries()),
			OrderBy:              d.GetOrderBy(),
			RowFilter:            d.GetRowFilter(),
		}
		in.Scope = scopeFromProto(d.GetScope())
		in.Columns = columnsFromProto(d.GetColumns())
		in.TimeColumn = d.GetTimeColumn()
		in.DateColumn = d.GetDateColumn()
		severityColumn = d.GetSeverityColumn()
		in.DefaultChosenColumns = d.GetDefaultChosenColumns()
	case *telescopev1.Source_Starrocks:
		d := cfg.Starrocks
		in.Data = &sourcesdomain.StarrocksData{
			Catalog: d.GetCatalog(), Database: d.GetDatabase(), Table: d.GetTable(), Settings: d.GetSettings(),
			GraphWindowSeconds:   int(d.GetGraphWindow().AsDuration() / time.Second),
			GraphParallelQueries: int(d.GetGraphParallelQueries()),
			OrderBy:              d.GetOrderBy(),
			RowFilter:            d.GetRowFilter(),
		}
		in.Scope = scopeFromProto(d.GetScope())
		in.Columns = columnsFromProto(d.GetColumns())
		in.TimeColumn = d.GetTimeColumn()
		in.DateColumn = d.GetDateColumn()
		severityColumn = d.GetSeverityColumn()
		in.DefaultChosenColumns = d.GetDefaultChosenColumns()
	case *telescopev1.Source_Docker:
		d := cfg.Docker
		in.Data = &sourcesdomain.DockerData{RowFilter: d.GetRowFilter()}
		in.DefaultChosenColumns = d.GetDefaultChosenColumns()
		in.SeverityRules = severityRulesFromProto(d.GetSeverityRules())
		in.ColumnDescriptions = descriptionsFromProto(d.GetColumnDescriptions())
	case *telescopev1.Source_Kubernetes:
		d := cfg.Kubernetes
		in.Data = &sourcesdomain.KubernetesData{
			Namespace:              d.GetNamespace(),
			NamespaceLabelSelector: d.GetNamespaceLabelSelector(),
			NamespaceFieldSelector: d.GetNamespaceFieldSelector(),
			PodLabelSelector:       d.GetPodLabelSelector(),
			PodFieldSelector:       d.GetPodFieldSelector(),
			MaxStreams:             int(d.GetMaxStreams()),
			RowFilter:              d.GetRowFilter(),
		}
		in.DefaultChosenColumns = d.GetDefaultChosenColumns()
		in.SeverityRules = severityRulesFromProto(d.GetSeverityRules())
		in.ColumnDescriptions = descriptionsFromProto(d.GetColumnDescriptions())
	}
	if stored != nil && (in.Kind == "docker" || in.Kind == "kubernetes") {
		in.Columns = stored.Columns
		in.TimeColumn = stored.TimeColumn
		in.DateColumn = stored.DateColumn
		severityColumn = stored.SeverityColumn
	}
	return in
}
