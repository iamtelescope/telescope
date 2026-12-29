package sources

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

var SupportedKinds = []string{"clickhouse", "starrocks", "docker", "kubernetes"}

const kindUnsupportedMessage = "Only these kinds are supported: " +
	"clickhouse, starrocks, docker, kubernetes"

var ErrUnsupportedKind = errors.New("sources: unsupported kind")

type FieldErrors = map[string]string

var allowedTimeColumnTypes = []string{
	"datetime",
	"datetime64",
	"uint64",
	"int64",
	"timestamp",
}

var allowedDateColumnTypes = []string{
	"date",
	"date32",
}

var allowedStarrocksTimeColumnTypes = []string{
	"datetime",
	"timestamp",
	"uint64",
	"int64",
	"bigint",
}

var allowedStarrocksDateColumnTypes = []string{
	"date",
}

func normalizeColumnType(fullType string) string {
	s := strings.ToLower(strings.TrimSpace(fullType))
	for {
		if inner, ok := unwrapColumnType(s, "nullable"); ok {
			s = inner
			continue
		}
		if inner, ok := unwrapColumnType(s, "lowcardinality"); ok {
			s = inner
			continue
		}
		break
	}
	if i := strings.IndexByte(s, '('); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func unwrapColumnType(s, wrapper string) (string, bool) {
	if strings.HasPrefix(s, wrapper+"(") && strings.HasSuffix(s, ")") {
		return strings.TrimSpace(s[len(wrapper)+1 : len(s)-1]), true
	}
	return "", false
}

type sourceCapability struct {
	rawQuery       bool
	severityRules  bool
	normalizeBody  bool
	defaultQueryMd string
}

var sourceCapabilities = map[string]sourceCapability{
	"clickhouse": {rawQuery: true, defaultQueryMd: "separate"},
	"starrocks":  {rawQuery: true, defaultQueryMd: "separate"},
	"docker":     {severityRules: true, normalizeBody: true, defaultQueryMd: "combined"},
	"kubernetes": {severityRules: true, normalizeBody: true, defaultQueryMd: "combined"},
}

func validateTopLevel(kind, slug, name string) FieldErrors {
	errs := FieldErrors{}
	if strings.TrimSpace(name) == "" {
		errs["name"] = "name is required"
	}
	if errMsg := validateSlug(slug); errMsg != "" {
		errs["slug"] = errMsg
	}
	if kind == "" {
		errs["kind"] = "kind is required"
	} else if !contains(SupportedKinds, kind) {
		errs["kind"] = kindUnsupportedMessage
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateSlug(s string) string {
	if err := common.ValidateSlug(s); err != nil {
		return err.Error()
	}
	return ""
}

const MaxColumnDescription = datasources.MaxColumnDescription

func validateColumns(in []Column) ([]Column, map[string]Column, string) {
	if in == nil {
		return nil, nil, "columns is required"
	}
	if len(in) == 0 {
		return nil, nil, "columns must define at least one column"
	}
	cols := make([]Column, 0, len(in))
	byName := make(map[string]Column, len(in))
	for _, col := range in {
		if _, dup := byName[col.Name]; dup {
			return nil, nil, fmt.Sprintf("column %q is defined more than once", col.Name)
		}
		if col.Type == "" {
			return nil, nil, fmt.Sprintf("column %q: type is required", col.Name)
		}
		col.Description = strings.TrimSpace(col.Description)
		if utf8.RuneCountInString(col.Description) > MaxColumnDescription {
			return nil, nil, fmt.Sprintf("column %q: description is longer than %d characters", col.Name, MaxColumnDescription)
		}
		cols = append(cols, col)
		byName[col.Name] = col
	}
	return cols, byName, ""
}

func facetError(cols []Column, timeColumn string) string {
	for _, c := range cols {
		if !c.Facet {
			continue
		}
		if c.Name == timeColumn {
			return fmt.Sprintf("column %q: the time column cannot be a facet", c.Name)
		}
		if !datasources.Facetable(c.Type, c.JSONString) {
			return fmt.Sprintf("column %q: a column that holds JSON, an array or a struct cannot be a facet", c.Name)
		}
	}
	return ""
}

func normalizeColumnList(in []string) ([]string, string) {
	if in == nil {
		return nil, "default_chosen_columns is required"
	}
	out := []string{}
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, "This field may not be blank"
	}
	return out, ""
}

type ValidatedInput struct {
	Kind                 string
	Type                 string
	Slug                 string
	Name                 string
	Description          string
	TimeColumn           string
	DateColumn           string
	SeverityColumn       string
	SeverityRules        *SeverityRules
	Columns              []Column
	DefaultChosenColumns []string
	ExecuteQueryOnOpen   bool
	Connection           string
	Data                 Data
	Scope                []ScopeField
}

func ValidateCreate(kind string, in Input) (*ValidatedInput, FieldErrors) {
	if errs := validateTopLevel(kind, in.Slug, in.Name); len(errs) > 0 {
		return nil, errs
	}
	errs := FieldErrors{}

	cleanColumns, columns, columnsErr := validateColumns(in.Columns)
	if columnsErr != "" {
		errs["columns"] = columnsErr
	}

	if in.Connection == "" {
		errs["connection"] = "connection is required"
	}

	dcc, dccErr := normalizeColumnList(in.DefaultChosenColumns)
	if dccErr != "" {
		errs["default_chosen_columns"] = dccErr
	} else if columns != nil {
		missing := []string{}
		for _, c := range dcc {
			if _, ok := columns[c]; !ok {
				missing = append(missing, fmt.Sprintf("column %s was not found in columns list", c))
			}
		}
		if len(missing) > 0 {
			errs["default_chosen_columns"] = strings.Join(missing, ", ")
		}
	}

	sourceType := in.Type
	if sourceType == "" {
		sourceType = TypeLogs
	}
	if msg := validateType(kind, sourceType); msg != "" {
		errs["type"] = msg
	}
	scope, scopeErr := validateScope(kind, sourceType, in, columns)
	if scopeErr != "" {
		errs["scope"] = scopeErr
	}

	if in.TimeColumn == "" {
		if sourceType != TypeGeneric {
			errs["time_column"] = "This field may not be blank"
		}
	} else if columns != nil {
		col, ok := columns[in.TimeColumn]
		if !ok {
			errs["time_column"] = fmt.Sprintf("column %s was not found in columns list", in.TimeColumn)
		} else {
			base := normalizeColumnType(col.Type)
			switch kind {
			case "clickhouse":
				if !contains(allowedTimeColumnTypes, base) {
					errs["time_column"] = "Column should have a valid time-related type"
				}
			case "starrocks":
				if !contains(allowedStarrocksTimeColumnTypes, base) {
					errs["time_column"] = "Column should have a valid time-related type"
				}
			}
		}
	}

	if columns != nil {
		if msg := facetError(cleanColumns, in.TimeColumn); msg != "" {
			errs["columns"] = msg
		}
	}

	if in.DateColumn != "" && columns != nil {
		col, ok := columns[in.DateColumn]
		if !ok {
			errs["date_column"] = fmt.Sprintf("column %s was not found in columns list", in.DateColumn)
		} else {
			base := normalizeColumnType(col.Type)
			switch kind {
			case "clickhouse":
				if !contains(allowedDateColumnTypes, base) {
					errs["date_column"] = "Column should have a valid date-related type"
				}
			case "starrocks":
				if !contains(allowedStarrocksDateColumnTypes, base) {
					errs["date_column"] = "Column should have a valid date-related type"
				}
			}
		}
	}

	severityCol := ""
	if in.SeverityColumn != nil {
		severityCol = *in.SeverityColumn
	}
	if sourceType == TypeGeneric {
		if severityCol != "" {
			errs["severity_column"] = "A source of the type generic has no severity"
		}
	} else if in.SeverityColumn == nil {
		errs["severity_column"] = "This field may not be blank"
	} else if severityCol != "" && columns != nil {
		if _, ok := columns[severityCol]; !ok {
			errs["severity_column"] = fmt.Sprintf("column %s was not found in columns list", severityCol)
		}
	}

	if rulesErr := validateSeverityRules(kind, in.SeverityRules); rulesErr != "" {
		errs["severity_rules"] = rulesErr
	}

	if dataErr := validateData(kind, in.Data); dataErr != "" {
		errs["data"] = dataErr
	} else if msg := validateRowFilter(kind, in.Data, cleanColumns); msg != "" {
		errs["row_filter"] = msg
	}

	if len(errs) > 0 {
		return nil, errs
	}

	execOnOpen := defaultExecuteQueryOnOpen(kind)
	if in.ExecuteQueryOnOpen != nil {
		execOnOpen = *in.ExecuteQueryOnOpen
	}

	return &ValidatedInput{
		Kind:                 kind,
		Type:                 sourceType,
		Slug:                 in.Slug,
		Name:                 in.Name,
		Description:          in.Description,
		TimeColumn:           in.TimeColumn,
		DateColumn:           in.DateColumn,
		SeverityColumn:       severityCol,
		SeverityRules:        normalizeSeverityRules(in.SeverityRules),
		Columns:              cleanColumns,
		DefaultChosenColumns: dcc,
		ExecuteQueryOnOpen:   execOnOpen,
		Connection:           in.Connection,
		Data:                 in.Data,
		Scope:                scope,
	}, nil
}

func defaultExecuteQueryOnOpen(kind string) bool {
	return kind != "kubernetes"
}

func normalizeSeverityRules(r *SeverityRules) *SeverityRules {
	if r == nil {
		return nil
	}
	out := *r
	if out.Extract == nil {
		out.Extract = []SeverityExtractRule{}
	}
	if out.Remap == nil {
		out.Remap = []SeverityRemapRule{}
	}
	return &out
}

func validateSeverityRules(kind string, r *SeverityRules) string {
	if r == nil {
		return ""
	}
	cap, ok := sourceCapabilities[kind]
	if !ok {
		return ""
	}
	if !cap.severityRules {
		return "Severity rules are only supported for docker and kubernetes sources"
	}
	for i, rule := range r.Extract {
		switch rule.Type {
		case "regex":
			if rule.Pattern == "" {
				return fmt.Sprintf("Rule %d: Regex rule must have 'pattern' field", i)
			}
			if _, err := regexp.Compile(rule.Pattern); err != nil {
				return fmt.Sprintf("Rule %d: Invalid regex pattern %q: %s", i, rule.Pattern, err)
			}
		case "json":
			if rule.Path == nil {
				return fmt.Sprintf("Rule %d: JSON rule must have 'path' field", i)
			}
			if len(rule.Path) == 0 {
				return fmt.Sprintf("Rule %d: JSON 'path' must not be empty", i)
			}
		default:
			return fmt.Sprintf("Rule %d: type must be 'json' or 'regex'", i)
		}
	}
	return ""
}

const maxStreamsCeiling = 100000

const (
	minGraphWindowSeconds   = 60
	maxGraphWindowSeconds   = 366 * 24 * 3600
	maxGraphParallelQueries = 16
)

func validateData(kind string, d Data) string {
	if dataIsNil(d) {
		if kind == "docker" {
			return ""
		}
		return "data is required"
	}
	if d.dataKind() != kind {
		return fmt.Sprintf("data is a %s configuration, not %s", d.dataKind(), kind)
	}
	switch v := d.(type) {
	case *ClickhouseData:
		if v.Database == "" {
			return "data.database is required"
		}
		if v.Table == "" {
			return "data.table is required"
		}
		if msg := forbidTimeoutSetting(v.Settings, "max_execution_time"); msg != "" {
			return msg
		}
		return validateGraph(v.GraphWindowSeconds, v.GraphParallelQueries)
	case *StarrocksData:
		if msg := forbidTimeoutSetting(v.Settings, "query_timeout"); msg != "" {
			return msg
		}
		if v.Catalog == "" {
			return "data.catalog is required"
		}
		if v.Database == "" {
			return "data.database is required"
		}
		if v.Table == "" {
			return "data.table is required"
		}
		return validateGraph(v.GraphWindowSeconds, v.GraphParallelQueries)
	case *KubernetesData:
		if v.MaxStreams < 0 {
			return "data.max_streams must be a positive number"
		}
		if v.MaxStreams > maxStreamsCeiling {
			return fmt.Sprintf("data.max_streams must not exceed %d", maxStreamsCeiling)
		}
	}
	return ""
}

func validateGraph(windowSeconds, parallelQueries int) string {
	if windowSeconds != 0 && (windowSeconds < minGraphWindowSeconds || windowSeconds > maxGraphWindowSeconds) {
		return fmt.Sprintf("data.graph_window_seconds must be between %d and %d", minGraphWindowSeconds, maxGraphWindowSeconds)
	}
	if parallelQueries < 0 || parallelQueries > maxGraphParallelQueries {
		return fmt.Sprintf("data.graph_parallel_queries must be between 1 and %d", maxGraphParallelQueries)
	}
	return ""
}

func forbidTimeoutSetting(settings, name string) string {
	re := regexp.MustCompile(`(?i)(^|[\s,])` + regexp.QuoteMeta(name) + `\s*=`)
	if re.MatchString(settings) {
		return fmt.Sprintf("data.settings must not set %s: the query timeout comes from the source limits", name)
	}
	return ""
}

func contains(s []string, target string) bool {
	for _, v := range s {
		if v == target {
			return true
		}
	}
	return false
}
