package query

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

var ErrViewChanged = errors.New("query: the saved view changed after the first page")

type (
	Diagnostic        = datasources.Diagnostic
	InvalidQueryError = datasources.InvalidQueryError
	TimeRange         = datasources.TimeRange
	Row               = datasources.ProjectedRow
	Warning           = datasources.Warning
	WarningCode       = datasources.WarningCode
)

const (
	WarningStreamsFailed      = datasources.WarningStreamsFailed
	WarningTimeGroupTruncated = datasources.WarningTimeGroupTruncated
)

const (
	defaultStart = "now-5m"
	defaultEnd   = "now"
)

type LogQuery struct {
	Query          string
	RawQuery       string
	Columns        *string
	ContextColumns map[string]string
	ContextValues  map[string]any
}

func (q *LogQuery) contextValues() map[string]any {
	if q.ContextValues != nil {
		return q.ContextValues
	}
	return contextColumns(q.ContextColumns)
}

type LogsRequest struct {
	Source    string
	Query     *LogQuery
	SavedView string
	Start     string
	End       string
	PageSize  int
	Resume    *Resume
	NoFilter  bool
	WholeRows bool
}

type Resume struct {
	Window      datasources.TimeRange
	Before      time.Time
	ViewVersion int
}

type ValueType int

const (
	TypeUnspecified ValueType = iota
	TypeString
	TypeInt
	TypeUint
	TypeDouble
	TypeBool
	TypeTime
	TypeBytes
	TypeList
	TypeMap
)

type Column struct {
	Name       string
	Type       ValueType
	SourceType string
}

type LogsPage struct {
	Window      datasources.TimeRange
	ViewVersion int
	Columns     []Column
	Rows        []datasources.ProjectedRow
	Next        *Resume
	Warnings    []datasources.Warning
	Read        datasources.ReadResult
}

type Service interface {
	ReadLogs(ctx context.Context, u model.Principal, req LogsRequest) (LogsPage, map[string]string, error)
	ReadHistogram(ctx context.Context, u model.Principal, req HistogramRequest) (Histogram, map[string]string, error)
	ReadFacets(ctx context.Context, u model.Principal, req FacetsRequest) (Facets, map[string]string, error)
	ReadColumnKeys(ctx context.Context, u model.Principal, req ColumnKeysRequest) (ColumnKeys, map[string]string, error)
	ReadScopeValues(ctx context.Context, u model.Principal, req ScopeValuesRequest) (ScopeValues, map[string]string, error)
	ReadKubernetesScope(ctx context.Context, u model.Principal, source string, req datasources.ScopeListQuery) (datasources.ScopeList, map[string]string, error)
	ReadColumnValues(ctx context.Context, u model.Principal, req ColumnValuesRequest) (ColumnValues, map[string]string, error)
	ReadKubernetesStreams(ctx context.Context, u model.Principal, req StreamsRequest) (datasources.StreamList, error)
	ReadDockerContainers(ctx context.Context, u model.Principal, source string) ([]datasources.Container, error)
	ValidateQuery(ctx context.Context, u model.Principal, req ValidateRequest) ([]Diagnostic, error)
}

type service struct {
	sources sourcesdomain.Service
	views   svdomain.Service
	now     func() time.Time
}

func NewService(sources sourcesdomain.Service, views svdomain.Service) Service {
	return &service{sources: sources, views: views, now: time.Now}
}

type spec struct {
	query          string
	rawQuery       string
	columns        *string
	contextColumns map[string]any
	start          string
	end            string
	viewStart      *time.Time
	viewEnd        *time.Time
	viewVersion    int
	groupBy        *string
}

func (svc *service) ReadLogs(ctx context.Context, u model.Principal, req LogsRequest) (LogsPage, map[string]string, error) {
	sp, inputErrs, err := svc.resolveSpec(ctx, u, specRequest{
		source: req.Source, query: req.Query, savedView: req.SavedView,
		start: req.Start, end: req.End, resume: req.Resume,
	})
	if err != nil {
		return LogsPage{}, nil, err
	}

	var window datasources.TimeRange
	readRange := window
	if req.Resume != nil {
		window = req.Resume.Window
		readRange = datasources.TimeRange{From: window.From, To: req.Resume.Before}
	} else {
		var windowErrs map[string]string
		window, windowErrs = svc.firstWindow(sp)
		inputErrs = merge(inputErrs, windowErrs)
		readRange = window
	}

	if req.NoFilter {
		sp.query, sp.rawQuery = "", ""
	}
	in := datasources.ReadInput{
		Query:          sp.query,
		RawQuery:       sp.rawQuery,
		Range:          readRange,
		ContextColumns: sp.contextColumns,
	}
	if sp.columns != nil {
		in.Columns = *sp.columns
	}
	page, fe, err := svc.sources.ReadPage(ctx, u, req.Source, sourcesdomain.PageRequest{
		Input:          in,
		PageSize:       req.PageSize,
		DefaultColumns: sp.columns == nil,
		WholeRows:      req.WholeRows,
		InputErrs:      inputErrs,
	})
	if err != nil || fe != nil {
		return LogsPage{}, fe, err
	}

	out := LogsPage{
		Window:      window,
		ViewVersion: sp.viewVersion,
		Columns:     make([]Column, len(page.Columns)),
		Rows:        page.Rows,
		Warnings:    page.Warnings,
		Read:        page.Read,
	}
	for i, c := range page.Columns {
		out.Columns[i] = columnOf(c)
	}
	if page.Next != nil {
		out.Next = &Resume{Window: window, Before: page.Next.Before, ViewVersion: sp.viewVersion}
	}
	return out, nil, nil
}

func merge(a, b map[string]string) map[string]string {
	if len(b) == 0 {
		return a
	}
	if a == nil {
		a = map[string]string{}
	}
	for k, v := range b {
		a[k] = v
	}
	return a
}

type specRequest struct {
	source    string
	query     *LogQuery
	savedView string
	start     string
	end       string
	resume    *Resume
}

func (svc *service) resolveSpec(ctx context.Context, u model.Principal, req specRequest) (spec, map[string]string, error) {
	sp := spec{start: req.start, end: req.end}
	switch {
	case req.query != nil && req.savedView != "":
		return spec{}, map[string]string{"spec": "Set either query or saved_view, not both."}, nil
	case req.savedView != "":
		v, err := svc.views.Get(ctx, u, req.source, req.savedView)
		if err != nil {
			return spec{}, nil, err
		}
		if req.resume != nil && req.resume.ViewVersion != v.Version {
			return spec{}, nil, ErrViewChanged
		}
		sp.viewVersion = v.Version
		sp.query = v.Data.Query
		sp.rawQuery = v.Data.RawQuery
		sp.columns = v.Data.Columns
		sp.contextColumns = contextColumns(v.Data.ContextColumns)
		sp.groupBy = v.Data.GraphGroupBy
		sp.viewStart, sp.viewEnd = viewPoint(v.Data.From), viewPoint(v.Data.To)
		if sp.start == "" && v.Data.From.Relative != "" {
			sp.start = v.Data.From.Relative
		}
		if sp.end == "" && v.Data.To.Relative != "" {
			sp.end = v.Data.To.Relative
		}
	case req.query != nil:
		sp.query = req.query.Query
		sp.rawQuery = req.query.RawQuery
		sp.columns = req.query.Columns
		sp.contextColumns = req.query.contextValues()
	default:
		return spec{}, map[string]string{"spec": "Set query or saved_view."}, nil
	}
	return sp, nil, nil
}

func viewPoint(p svdomain.TimePoint) *time.Time {
	if p.Relative != "" || p.Absolute == nil {
		return nil
	}
	t := p.Absolute.UTC()
	return &t
}

func (svc *service) firstWindow(sp spec) (datasources.TimeRange, map[string]string) {
	now := svc.now()
	errs := map[string]string{}
	from, ok := pick(sp.start, sp.viewStart, defaultStart, now, "from", errs)
	to, ok2 := pick(sp.end, sp.viewEnd, defaultEnd, now, "to", errs)
	if ok && ok2 && !from.Before(to) {
		errs["from"] = datasources.ErrRangeOrder
	}
	if len(errs) > 0 {
		return datasources.TimeRange{}, errs
	}
	return datasources.TimeRange{From: from, To: to}, nil
}

func pick(value string, view *time.Time, fallback string, now time.Time, field string, errs map[string]string) (time.Time, bool) {
	if value == "" && view != nil {
		if !datasources.WithinTimeBounds(*view) {
			errs[field] = datasources.ErrTimeBounds
			return time.Time{}, false
		}
		return *view, true
	}
	if value == "" {
		value = fallback
	}
	t, err := ParseTimePoint(value, now)
	if err != nil {
		errs[field] = err.Error()
		return time.Time{}, false
	}
	return t, true
}

var errTimeBounds = errors.New(datasources.ErrTimeBounds)

var errTimePoint = errors.New(`Expected an RFC 3339 time, "now", or "now-N" with a unit of d, h, m or s, for example "now-15m".`)

func ParseTimePoint(value string, now time.Time) (time.Time, error) {
	value = strings.TrimSpace(value)
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		if !datasources.WithinTimeBounds(t) {
			return time.Time{}, errTimeBounds
		}
		return t.UTC(), nil
	}
	if !datasources.RelativeTimeRe.MatchString(value) {
		return time.Time{}, errTimePoint
	}
	return datasources.ParseTimeString(value, now)
}

func contextColumns(in map[string]string) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func columnOf(c datasources.ProjectedColumn) Column {
	switch {
	case c.OutputType != "":
		return Column{Name: c.Name, Type: typeOfOutput(c.OutputType)}
	case c.Segmented:
		return Column{Name: c.Name, Type: TypeUnspecified}
	}
	if c.Source.JSONString {
		return Column{Name: c.Name, Type: TypeUnspecified, SourceType: c.Source.Type}
	}
	return Column{Name: c.Name, Type: TypeOfSource(c.Source.Type), SourceType: c.Source.Type}
}

func typeOfOutput(t string) ValueType {
	switch t {
	case "string":
		return TypeString
	case "int":
		return TypeInt
	case "float":
		return TypeDouble
	case "bool":
		return TypeBool
	case "array":
		return TypeList
	case "map":
		return TypeMap
	}
	return TypeUnspecified
}

func TypeOfSource(sourceType string) ValueType {
	t := strings.ToLower(strings.TrimSpace(sourceType))
	for {
		unwrapped := false
		for _, w := range []string{"nullable(", "lowcardinality("} {
			if strings.HasPrefix(t, w) && strings.HasSuffix(t, ")") {
				t = strings.TrimSpace(t[len(w) : len(t)-1])
				unwrapped = true
			}
		}
		if !unwrapped {
			break
		}
	}
	base := t
	if i := strings.IndexAny(base, "( "); i >= 0 {
		base = base[:i]
	}
	switch {
	case base == "array":
		return TypeList
	case base == "map", base == "tuple", base == "struct":
		return TypeMap
	case base == "bool", base == "boolean":
		return TypeBool
	case base == "datetime", base == "datetime64", base == "date", base == "date32", base == "timestamp":
		return TypeTime
	case strings.HasPrefix(base, "uint"):
		return TypeUint
	case strings.HasPrefix(base, "int"), base == "bigint", base == "smallint", base == "tinyint", base == "largeint":
		return TypeInt
	case strings.HasPrefix(base, "float"), base == "double", base == "real":
		return TypeDouble
	case base == "string", base == "fixedstring", base == "varchar", base == "char", base == "text",
		base == "uuid", base == "ipv4", base == "ipv6", strings.HasPrefix(base, "enum"),
		strings.HasPrefix(base, "decimal"):
		return TypeString
	}
	return TypeUnspecified
}

type ScopeValuesRequest struct {
	Source         string
	Column         string
	Search         string
	ContextColumns map[string]string
}

type ScopeValues struct {
	Values []string
	Total  int
}

func (svc *service) ReadScopeValues(ctx context.Context, u model.Principal, req ScopeValuesRequest) (ScopeValues, map[string]string, error) {
	res, fe, err := svc.sources.ScopeValues(ctx, u, req.Source, sourcesdomain.ScopeValuesRequest{
		Field: req.Column, Search: req.Search, Selected: contextColumns(req.ContextColumns),
	})
	if err != nil || fe != nil {
		return ScopeValues{}, fe, err
	}
	return ScopeValues{Values: res.Items, Total: res.Total}, nil, nil
}

func (svc *service) ReadKubernetesScope(ctx context.Context, u model.Principal, source string, req datasources.ScopeListQuery) (datasources.ScopeList, map[string]string, error) {
	return svc.sources.ListScope(ctx, u, source, req)
}

type ValidateRequest struct {
	Source   string
	Query    string
	Columns  string
	GroupBy  string
	RawQuery string
}

func (svc *service) ValidateQuery(ctx context.Context, u model.Principal, req ValidateRequest) ([]Diagnostic, error) {
	return svc.sources.ValidateQuery(ctx, u, req.Source, datasources.QueryCheck{
		Query:    req.Query,
		Columns:  req.Columns,
		GroupBy:  strings.TrimSpace(req.GroupBy),
		RawQuery: req.RawQuery,
	})
}
