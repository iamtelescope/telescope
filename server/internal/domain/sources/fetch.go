package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type UnsupportedKindError struct{ Kind string }

func (e *UnsupportedKindError) Error() string {
	return "sources: unsupported source kind: " + e.Kind
}

type DataSourceError struct{ Err error }

func (e *DataSourceError) Error() string { return e.Err.Error() }
func (e *DataSourceError) Unwrap() error { return e.Err }

func dataSourceError(ctx context.Context, source, kind string, err error) *DataSourceError {
	safe := datasources.HideAddress(err)
	var unreachable *datasources.UnreachableError
	if errors.As(safe, &unreachable) {
		slog.Default().LogAttrs(ctx, slog.LevelWarn, "data source could not be reached",
			slog.String("source", source),
			slog.String("kind", kind),
			slog.String("reason", unreachable.Reason),
			slog.String("error", err.Error()))
	}
	return &DataSourceError{Err: safe}
}

type Limiter interface {
	Acquire(ctx context.Context, u model.Principal, src guardrails.SourceRef, op guardrails.Operation, window time.Duration) (guardrails.Grant, error)
}

type fetchTarget struct {
	src                datasources.SourceContext
	connData           json.RawMessage
	ds                 datasources.DataSource
	ref                guardrails.SourceRef
	scope              []ScopeField
	requestDiagnostics bool
	sourceID           int64
	sourceEtag         string
	connectionID       int64
	connectionEtag     string
}

func (svc *service) prepareFetch(ctx context.Context, u model.Principal, slug string) (fetchTarget, error) {
	row, conn, perms, err := svc.ResolveForFetch(ctx, u, slug)
	if err != nil {
		return fetchTarget{}, err
	}
	if row.Type == TypeGeneric {
		return fetchTarget{}, ErrNotLogs
	}
	return svc.target(ctx, row, conn, perms)
}

func (svc *service) target(ctx context.Context, row store.Source, conn store.Connection, perms []string) (fetchTarget, error) {
	scope, err := decodeScope(row)
	if err != nil {
		return fetchTarget{}, err
	}
	data, err := decodeStoredData(row.Kind, row.Data)
	if err != nil && !errors.Is(err, ErrUnsupportedKind) {
		return fetchTarget{}, err
	}
	ds, err := datasources.Get(row.Kind)
	if err != nil {
		if errors.Is(err, datasources.ErrUnsupportedKind) {
			return fetchTarget{}, &UnsupportedKindError{Kind: row.Kind}
		}
		return fetchTarget{}, err
	}
	connData, err := svc.secrets.ResolveSecrets(ctx, conn)
	if err != nil {
		return fetchTarget{}, err
	}
	src := datasources.SourceContext{
		ID:              row.ID,
		Slug:            row.Slug,
		Kind:            row.Kind,
		TimeColumn:      row.TimeColumn,
		DateColumn:      row.DateColumn,
		UniqColumn:      row.UniqColumn,
		SeverityColumn:  row.SeverityColumn,
		SeverityRules:   row.SeverityRules,
		SupportRawQuery: row.SupportRawQuery,
		HasRawQueryPerm: slices.Contains(perms, rbac.PermSourceRawQuery),
		Data:            row.Data,
		Columns:         row.Columns,
		ContextColumns:  row.ContextColumns,
		Scope:           scopeFilters(scope),
		RowFilter:       rowFilterOf(data),
	}
	if cols, err := decodeStoredStringList(row.DefaultChosenColumns); err == nil {
		src.DefaultColumns = cols
	}
	ref := guardrails.SourceRef{ID: row.ID, Slug: row.Slug, ConnectionID: conn.ID, ConnectionSlug: conn.Slug}
	return fetchTarget{
		src: src, connData: connData, ds: ds, ref: ref, scope: scope,
		requestDiagnostics: slices.Contains(perms, rbac.PermSourceViewRequestDiagnostics),
		sourceID:           row.ID, sourceEtag: row.Etag, connectionID: conn.ID, connectionEtag: conn.Etag,
	}, nil
}

type fetchRun struct {
	parent  context.Context
	ctx     context.Context
	cancel  context.CancelFunc
	grant   guardrails.Grant
	labels  [3]string
	began   time.Time
	outcome string
	sent    func() int
}

func newRun(ctx context.Context, t fetchTarget, op datasources.Operation) *fetchRun {
	ctx, sent := datasources.CountQueries(ctx)
	return &fetchRun{parent: ctx, sent: sent, labels: [3]string{t.src.Slug, t.src.Kind, string(op)}, began: time.Now(), outcome: outcomeOK}
}

func (r *fetchRun) end() {
	r.cancel()
	if r.grant.Release != nil {
		r.grant.Release()
	}
	sourceQueries.WithLabelValues(r.labels[0], r.labels[1], r.labels[2], r.outcome).Inc()
	sourceQueryDuration.WithLabelValues(r.labels[:]...).Observe(time.Since(r.began).Seconds())
	if n := r.sent(); n > 0 {
		sourceSQLQueries.WithLabelValues(r.labels[:]...).Observe(float64(n))
	}
}

func (r *fetchRun) invalid() {
	r.outcome = outcomeInvalid
}

func (r *fetchRun) stopped(at time.Time) {
	if !at.IsZero() {
		r.outcome = outcomePartial
	}
}

func (r *fetchRun) fail(err error) error {
	if te := r.grant.TimeoutErr(r.parent, r.ctx, err); te != nil {
		r.outcome = outcomeTimeout
		return te
	}
	if r.parent.Err() != nil {
		r.outcome = outcomeCanceled
	} else {
		r.outcome = outcomeError
	}
	return dataSourceError(r.parent, r.labels[0], r.labels[1], err)
}

func (svc *service) start(ctx context.Context, u model.Principal, t fetchTarget, op datasources.Operation, window time.Duration) (*fetchRun, map[string]string, error) {
	run := newRun(ctx, t, op)
	if datasources.IsLocal(t.ds, op) {
		run.ctx, run.cancel = context.WithCancel(run.parent)
		return run, nil, nil
	}
	grant, err := svc.limiter.Acquire(ctx, u, t.ref, guardrails.Operation(op), window)
	if err != nil {
		var we *guardrails.WindowError
		var qe *guardrails.QuotaError
		outcome := outcomeError
		reversed := errors.Is(err, guardrails.ErrReversedWindow)
		if errors.As(err, &we) || errors.As(err, &qe) || reversed {
			outcome = outcomeRefused
		}
		sourceQueries.WithLabelValues(run.labels[0], run.labels[1], run.labels[2], outcome).Inc()
		if we != nil || reversed {
			return nil, map[string]string{"from": err.Error()}, nil
		}
		return nil, nil, err
	}
	run.grant = grant
	run.ctx, run.cancel = grant.WithTimeout(run.parent)
	return run, nil, nil
}

func withContextCheck(t *fetchTarget, in ReadInput, fe map[string]string) map[string]string {
	if len(t.scope) > 0 {
		return bindScope(t, in.ContextColumns, fe)
	}
	msg := datasources.CheckContextColumns(t.src.Kind, in.ContextColumns)
	if checker, ok := t.ds.(datasources.ContextChecker); ok && msg == "" {
		msg = checker.CheckContextColumns(in.ContextColumns)
	}
	if msg == "" {
		return fe
	}
	if fe == nil {
		fe = map[string]string{}
	}
	fe["context_columns"] = msg
	return fe
}

func validateReadInput(in ReadInput, needRows bool, inputErrs map[string]string) map[string]string {
	errs := map[string]string{}
	for k, v := range inputErrs {
		errs[k] = v
	}
	_, fromGiven := errs["from"]
	_, toGiven := errs["to"]
	if rangeRefused := fromGiven || toGiven; !rangeRefused {
		if in.Range.From.IsZero() {
			errs["from"] = "This field may not be blank."
		}
		if in.Range.To.IsZero() {
			errs["to"] = "This field may not be blank."
		}
	}
	for field, t := range map[string]time.Time{"from": in.Range.From, "to": in.Range.To} {
		if _, bad := errs[field]; !bad && !t.IsZero() && !datasources.WithinTimeBounds(t) {
			errs[field] = datasources.ErrTimeBounds
		}
	}
	_, badFrom := errs["from"]
	_, badTo := errs["to"]
	if !badFrom && !badTo && !in.Range.From.Before(in.Range.To) {
		errs["from"] = datasources.ErrRangeOrder
	}
	if needRows {
		if strings.TrimSpace(in.Columns) == "" {
			errs["columns"] = "This field may not be blank."
		}
		if in.Limit <= 0 {
			errs["limit"] = "This field is required."
		} else if in.Limit > datasources.MaxPageSize {
			errs["limit"] = fmt.Sprintf("Ensure this value is between 1 and %d.", datasources.MaxPageSize)
		}
	}
	if len(errs) == 0 {
		return nil
	}
	return errs
}

func (svc *service) FetchData(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (datasources.ReadResult, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.ReadResult{}, nil, err
	}
	if fe := bindScope(&t, in.ContextColumns, validateReadInput(in, true, inputErrs)); fe != nil {
		return datasources.ReadResult{}, fe, nil
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationLogs, in.Range.Duration())
	if err != nil || fe != nil {
		return datasources.ReadResult{}, fe, err
	}
	defer run.end()
	in.MaxBytes = datasources.MaxReadBytes
	in.WithSQL = t.requestDiagnostics
	res, fieldErrs, err := datasources.ReadFirstPage(run.ctx, t.ds, t.src, t.connData, in)
	if err != nil {
		return datasources.ReadResult{Windows: res.Windows}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return datasources.ReadResult{}, fieldErrs, nil
	}
	run.stopped(res.StoppedAt)
	if in.RowFacets {
		if columns, byKey, err := sourceFacetColumns(t); err == nil && len(columns) > 0 {
			facets := datasources.RowFacets(res, columns, byKey, in)
			res.Facets = &facets
		}
	}
	return res, nil, nil
}

func (svc *service) FetchGraphData(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (Histogram, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return Histogram{}, nil, err
	}
	if fe := bindScope(&t, in.ContextColumns, validateReadInput(in, false, inputErrs)); fe != nil {
		return Histogram{}, fe, nil
	}
	if in.Step <= 0 {
		in.Step = datasources.AutoStep(in.Range)
	} else if msg := datasources.ValidateStep(in.Range, in.Step); msg != "" {
		return Histogram{}, map[string]string{"step": msg}, nil
	}
	queries := func() []datasources.SentQuery { return nil }
	if t.requestDiagnostics {
		ctx, queries = datasources.RecordQueries(ctx)
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationHistogram, in.Range.Duration())
	if err != nil || fe != nil {
		return Histogram{}, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.FetchGraphData(run.ctx, t.src, t.connData, in)
	if err != nil {
		return Histogram{Queries: queries()}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return Histogram{}, fieldErrs, nil
	}
	res.Queries = queries()
	return res, nil, nil
}

type HistogramRequest struct {
	Input     ReadInput
	InputErrs map[string]string
}

func (svc *service) ReadHistogram(ctx context.Context, u model.Principal, slug string, req HistogramRequest) (Histogram, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return Histogram{}, nil, err
	}
	in := req.Input
	if strings.TrimSpace(in.RawQuery) != "" && !t.src.HasRawQueryPerm {
		return Histogram{}, nil, ErrInsufficientPermissions
	}
	if fe := withContextCheck(&t, in, validateReadInput(in, false, req.InputErrs)); fe != nil {
		return Histogram{}, fe, nil
	}
	if err := precheck(t, datasources.QueryCheck{Query: in.Query, GroupBy: in.GroupBy}); err != nil {
		return Histogram{}, nil, err
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationHistogram, in.Range.Duration())
	if err != nil || fe != nil {
		return Histogram{}, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.FetchGraphData(run.ctx, t.src, t.connData, in)
	if err != nil {
		return Histogram{}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return Histogram{}, fieldErrs, nil
	}
	res.GroupType = datasources.GroupColumnType(in.GroupBy, t.src)
	return res, nil, nil
}

func bodyWindow(body []byte) (time.Duration, map[string]string, error) {
	var in struct {
		From json.RawMessage `json:"from"`
		To   json.RawMessage `json:"to"`
	}
	if err := json.Unmarshal(body, &in); err != nil {
		return 0, nil, &DataSourceError{Err: fmt.Errorf("invalid request body: %w", err)}
	}
	r, fe := datasources.ParseRangeFields(in.From, in.To, time.Now())
	if fe != nil {
		return 0, fe, nil
	}
	return r.Duration(), nil, nil
}

func (svc *service) startBody(ctx context.Context, u model.Principal, t fetchTarget, op datasources.Operation, body []byte) (*fetchRun, map[string]string, error) {
	if datasources.IsLocal(t.ds, op) {
		return svc.start(ctx, u, t, op, 0)
	}
	window, fe, err := bodyWindow(body)
	if err != nil || fe != nil {
		return nil, fe, err
	}
	return svc.start(ctx, u, t, op, window)
}

func (svc *service) Autocomplete(ctx context.Context, u model.Principal, slug string, body []byte) (any, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, nil, err
	}
	if fe, err := bindBodyScope(&t, body); err != nil || fe != nil {
		return nil, fe, err
	}
	run, fe, err := svc.startBody(ctx, u, t, datasources.OperationAutocomplete, body)
	if err != nil || fe != nil {
		return nil, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.Autocomplete(run.ctx, t.src, t.connData, json.RawMessage(body))
	if err != nil {
		return nil, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return nil, fieldErrs, nil
	}
	return res, nil, nil
}

func (svc *service) DiscoverJSONKeys(ctx context.Context, u model.Principal, slug string, body []byte) (any, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, nil, err
	}
	if fe, err := bindBodyScope(&t, body); err != nil || fe != nil {
		return nil, fe, err
	}
	run, fe, err := svc.startBody(ctx, u, t, datasources.OperationJSONKeys, body)
	if err != nil || fe != nil {
		return nil, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.DiscoverJSONKeys(run.ctx, t.src, t.connData, json.RawMessage(body))
	if err != nil {
		return nil, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return nil, fieldErrs, nil
	}
	return res, nil, nil
}

func (svc *service) FetchDataAndGraph(ctx context.Context, u model.Principal, slug string, in ReadInput, inputErrs map[string]string) (datasources.DataAndGraph, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return datasources.DataAndGraph{}, nil, err
	}
	if fe := validateReadInput(in, true, inputErrs); fe != nil {
		return datasources.DataAndGraph{}, fe, nil
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationLogs, in.Range.Duration())
	if err != nil || fe != nil {
		return datasources.DataAndGraph{}, fe, err
	}
	defer run.end()
	in.Step = datasources.AutoStep(in.Range)
	in.MaxBytes = datasources.MaxReadBytes
	if in.FacetColumns, _, err = sourceFacetColumns(t); err != nil {
		return datasources.DataAndGraph{}, nil, err
	}
	res, fieldErrs, err := datasources.ReadFirstPageAndGraph(run.ctx, t.ds, t.src, t.connData, in)
	if err != nil {
		return datasources.DataAndGraph{}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return datasources.DataAndGraph{}, fieldErrs, nil
	}
	run.stopped(res.Read.StoppedAt)
	return res, nil, nil
}

func (svc *service) GetContextColumnData(ctx context.Context, u model.Principal, slug string, body []byte) (any, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, nil, err
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationScope, 0)
	if err != nil || fe != nil {
		return nil, fe, err
	}
	defer run.end()
	res, fieldErrs, err := t.ds.GetContextColumnData(run.ctx, t.src, t.connData, json.RawMessage(body))
	if err != nil {
		return nil, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return nil, fieldErrs, nil
	}
	return res, nil, nil
}

func (svc *service) GetAllContextColumnsData(ctx context.Context, u model.Principal, slug string) (any, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return nil, err
	}
	run, _, err := svc.start(ctx, u, t, datasources.OperationScope, 0)
	if err != nil {
		return nil, err
	}
	defer run.end()
	data, err := t.ds.GetAllContextColumnsData(run.ctx, t.src, t.connData)
	if err != nil {
		return nil, run.fail(err)
	}
	return data, nil
}

type PageRequest struct {
	Input          ReadInput
	PageSize       int
	DefaultColumns bool
	WholeRows      bool
	InputErrs      map[string]string
}

func (svc *service) ReadPage(ctx context.Context, u model.Principal, slug string, req PageRequest) (Page, map[string]string, error) {
	t, err := svc.prepareFetch(ctx, u, slug)
	if err != nil {
		return Page{}, nil, err
	}
	in := req.Input
	if strings.TrimSpace(in.RawQuery) != "" && !t.src.HasRawQueryPerm {
		return Page{}, nil, ErrInsufficientPermissions
	}
	if req.DefaultColumns {
		in.Columns = strings.Join(t.src.DefaultColumns, ", ")
	}
	pageSize, fe := validatePageInput(in, req.PageSize, req.InputErrs)
	if fe = withContextCheck(&t, in, fe); fe != nil {
		return Page{}, fe, nil
	}
	if err := precheck(t, datasources.QueryCheck{Query: in.Query, Columns: in.Columns}); err != nil {
		return Page{}, nil, err
	}
	run, fe, err := svc.start(ctx, u, t, datasources.OperationLogs, in.Range.Duration())
	if err != nil || fe != nil {
		return Page{}, fe, err
	}
	defer run.end()
	read := datasources.ReadPage
	if req.WholeRows {
		read = datasources.ReadWholeRows
	}
	page, fieldErrs, err := read(run.ctx, t.ds, t.src, t.connData, in, pageSize)
	if err != nil {
		return Page{}, nil, run.fail(err)
	}
	if len(fieldErrs) > 0 {
		run.invalid()
		return Page{}, fieldErrs, nil
	}
	run.stopped(page.StoppedAt)
	return page, nil, nil
}

func validatePageInput(in ReadInput, pageSize int, inputErrs map[string]string) (int, map[string]string) {
	fe := validateReadInput(in, false, inputErrs)
	add := func(field, msg string) {
		if fe == nil {
			fe = map[string]string{}
		}
		fe[field] = msg
	}
	if strings.TrimSpace(in.Columns) == "" {
		add("columns", "This field may not be blank.")
	} else if len(in.Columns) > datasources.MaxColumnsBytes {
		add("columns", fmt.Sprintf("must be at most %d bytes", datasources.MaxColumnsBytes))
	}
	if pageSize == 0 {
		pageSize = datasources.DefaultPageSize
	}
	if pageSize < 0 || pageSize > datasources.MaxPageSize {
		add("page_size", fmt.Sprintf("Ensure this value is between 1 and %d.", datasources.MaxPageSize))
	}
	return pageSize, fe
}
