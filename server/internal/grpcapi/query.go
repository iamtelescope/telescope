package grpcapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

type queryService struct {
	telescopev1.UnimplementedQueryServiceServer
	query   querydomain.Service
	tail    querydomain.TailService
	recheck Recheck
	logger  *slog.Logger
}

var queryErrors = errorTable{
	{match: is(sourcesdomain.ErrNotFound), code: codes.NotFound, message: "source not found"},
	{match: is(svdomain.ErrNotFound), code: codes.NotFound, message: "saved view not found"},
	{match: is(sourcesdomain.ErrInsufficientPermissions), code: codes.PermissionDenied, message: "permission denied"},
	{match: is(sourcesdomain.ErrNotLogs), code: codes.FailedPrecondition, message: sourcesdomain.NotLogsMessage},
	{match: is(querydomain.ErrViewChanged), code: codes.Aborted, message: "the saved view changed after the first page; start again without page_token"},
	{match: is(context.DeadlineExceeded), code: codes.DeadlineExceeded, message: "the query ran out of time"},
	{match: as[*sourcesdomain.UnsupportedKindError](), code: codes.FailedPrecondition, errText: true},
	{match: as[*sourcesdomain.DataSourceError](), code: codes.Unavailable, errText: true, reason: telescopev1.ErrorReason_DATA_SOURCE_ERROR},
}

var queryFieldPaths = map[string]string{
	"from":      "start",
	"to":        "end",
	"columns":   "query.columns",
	"query":     "query.query",
	"raw_query": "query.raw_query",
	"group_by":  "group_column",
}

type logsToken struct {
	From        int64  `json:"f"`
	To          int64  `json:"t"`
	Before      int64  `json:"b"`
	ViewVersion int    `json:"v,omitempty"`
	Fingerprint string `json:"p"`
}

func (s *queryService) QueryLogs(ctx context.Context, req *telescopev1.QueryLogsRequest) (*telescopev1.QueryLogsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetPageSize() < 0 {
		return nil, invalidArgument(map[string]string{"page_size": "must not be negative"})
	}
	in := querydomain.LogsRequest{
		Source:    req.GetSource(),
		SavedView: req.GetSavedView(),
		Start:     req.GetStart(),
		End:       req.GetEnd(),
		PageSize:  int(req.GetPageSize()),
	}
	if q := req.GetQuery(); q != nil {
		in.Query = &querydomain.LogQuery{
			Query:          q.GetQuery(),
			RawQuery:       q.GetRawQuery(),
			Columns:        q.Columns,
			ContextColumns: q.GetContextColumns(),
		}
	}
	fp := logsFingerprint(req)
	if req.GetPageToken() != "" {
		t, ok := decodeLogsToken(req.GetPageToken())
		if !ok {
			return nil, invalidArgument(map[string]string{"page_token": "not a page token"})
		}
		if t.Fingerprint != fp {
			return nil, invalidArgument(map[string]string{"page_token": "the token belongs to a request with other parameters"})
		}
		in.Resume = &querydomain.Resume{
			Window:      querydomain.TimeRange{From: time.Unix(0, t.From).UTC(), To: time.Unix(0, t.To).UTC()},
			Before:      time.Unix(0, t.Before).UTC(),
			ViewVersion: t.ViewVersion,
		}
	}

	page, fieldErrs, err := s.query.ReadLogs(ctx, caller, in)
	if err != nil {
		return nil, s.readError(ctx, err, specPaths(in.SavedView != "", queryFieldPaths))
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(queryFieldPaths, k) })
	}

	out := &telescopev1.QueryLogsResponse{
		Columns: make([]*telescopev1.LogColumn, len(page.Columns)),
		Rows:    make([]*telescopev1.LogRow, len(page.Rows)),
	}
	for i, c := range page.Columns {
		out.Columns[i] = &telescopev1.LogColumn{Name: c.Name, Type: valueTypeToProto(c.Type), SourceType: c.SourceType}
	}
	for i, r := range page.Rows {
		values := make([]*telescopev1.Value, len(r.Values))
		for j, v := range r.Values {
			values[j] = toValue(v)
		}
		out.Rows[i] = &telescopev1.LogRow{LogTime: timestamppb.New(r.Time), Values: values}
	}
	for _, w := range page.Warnings {
		out.Warnings = append(out.Warnings, &telescopev1.QueryWarning{Code: warningCodeToProto(w.Code), Message: w.Message})
	}
	if page.Next != nil {
		out.NextPageToken = encodeLogsToken(logsToken{
			From:        page.Next.Window.From.UnixNano(),
			To:          page.Next.Window.To.UnixNano(),
			Before:      page.Next.Before.UnixNano(),
			ViewVersion: page.Next.ViewVersion,
			Fingerprint: fp,
		})
	}
	return out, fitsClient(out, "ask for a smaller page_size or fewer columns")
}

func (s *queryService) QueryHistogram(ctx context.Context, req *telescopev1.QueryHistogramRequest) (*telescopev1.QueryHistogramResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	in := querydomain.HistogramRequest{
		Source:      req.GetSource(),
		SavedView:   req.GetSavedView(),
		Start:       req.GetStart(),
		End:         req.GetEnd(),
		GroupColumn: req.GroupColumn,
		WholeWindow: req.GetWholeWindow(),
	}
	if req.MaxGroups != nil {
		n := int(req.GetMaxGroups())
		in.MaxGroups = &n
	}
	if q := req.GetQuery(); q != nil {
		in.Query = &querydomain.HistogramQuery{
			Query:          q.GetQuery(),
			RawQuery:       q.GetRawQuery(),
			ContextColumns: q.GetContextColumns(),
		}
	}
	if st := req.GetStep(); st != nil {
		if err := st.CheckValid(); err != nil || st.AsDuration() <= 0 {
			return nil, invalidArgument(map[string]string{"step": "The step must be positive."})
		}
		in.Step = st.AsDuration()
	}

	h, fieldErrs, err := s.query.ReadHistogram(ctx, caller, in)
	if err != nil {
		return nil, s.readError(ctx, err, specPaths(in.SavedView != "", queryFieldPaths))
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(queryFieldPaths, k) })
	}

	out := &telescopev1.QueryHistogramResponse{
		Step:        durationpb.New(h.Step),
		BucketTimes: make([]*timestamppb.Timestamp, len(h.Times)),
		Series:      make([]*telescopev1.HistogramSeries, len(h.Series)),
		Total:       h.Total,
	}
	for i, t := range h.Times {
		out.BucketTimes[i] = timestamppb.New(t)
	}
	for i, sr := range h.Series {
		series := &telescopev1.HistogramSeries{Counts: sr.Counts, Others: sr.Others}
		if h.Grouped && !sr.Others {
			series.Group = groupValue(sr.Group)
		}
		out.Series[i] = series
	}
	for _, w := range h.Warnings {
		out.Warnings = append(out.Warnings, &telescopev1.QueryWarning{Code: warningCodeToProto(w.Code), Message: w.Message})
	}
	return out, fitsClient(out, "narrow the window, raise step, filter the query or group by a column with fewer values")
}

var columnKeysFieldPaths = map[string]string{
	"from":    "start",
	"to":      "end",
	"columns": "column",
}

func (s *queryService) QueryColumnKeys(ctx context.Context, req *telescopev1.QueryColumnKeysRequest) (*telescopev1.QueryColumnKeysResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	if req.GetSampleSize() < 0 {
		return nil, invalidArgument(map[string]string{"sample_size": "must not be negative"})
	}
	keys, fieldErrs, err := s.query.ReadColumnKeys(ctx, caller, querydomain.ColumnKeysRequest{
		Source:         req.GetSource(),
		Column:         req.GetColumn(),
		Query:          req.GetQuery(),
		ContextColumns: req.GetContextColumns(),
		Start:          req.GetStart(),
		End:            req.GetEnd(),
		SampleSize:     int(req.GetSampleSize()),
	})
	if err != nil {
		return nil, s.readError(ctx, err, columnKeysFieldPaths)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(columnKeysFieldPaths, k) })
	}
	out := &telescopev1.QueryColumnKeysResponse{
		Keys:        make([]*telescopev1.ColumnKey, len(keys.Keys)),
		SampledRows: int32(keys.SampledRows),
		Truncated:   keys.Truncated,
	}
	for i, k := range keys.Keys {
		types := make([]telescopev1.ValueType, len(k.Types))
		for j, t := range k.Types {
			types[j] = valueTypeToProto(t)
		}
		out.Keys[i] = &telescopev1.ColumnKey{Path: k.Path, FlyqlKey: k.FlyQLKey, Types: types, RowCount: int32(k.Rows)}
	}
	for _, w := range keys.Warnings {
		out.Warnings = append(out.Warnings, &telescopev1.QueryWarning{Code: warningCodeToProto(w.Code), Message: w.Message})
	}
	return out, fitsClient(out, "set a smaller sample_size")
}

var scopeValuesFieldPaths = map[string]string{
	"field":    "column",
	"selected": "context_columns",
}

func (s *queryService) QueryScopeValues(ctx context.Context, req *telescopev1.QueryScopeValuesRequest) (*telescopev1.QueryScopeValuesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	values, fieldErrs, err := s.query.ReadScopeValues(ctx, caller, querydomain.ScopeValuesRequest{
		Source:         req.GetSource(),
		Column:         req.GetColumn(),
		Search:         req.GetSearch(),
		ContextColumns: req.GetContextColumns(),
	})
	if err != nil {
		return nil, s.readError(ctx, err, scopeValuesFieldPaths)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(scopeValuesFieldPaths, k) })
	}
	out := &telescopev1.QueryScopeValuesResponse{Total: int64(values.Total)}
	for _, v := range values.Values {
		out.Values = append(out.Values, validUTF8(v))
	}
	return out, fitsClient(out, "use search to get fewer values")
}

var scopeLevels = map[telescopev1.KubernetesScopeLevel]datasources.ScopeLevel{
	telescopev1.KubernetesScopeLevel_KUBERNETES_SCOPE_LEVEL_UNSPECIFIED: datasources.ScopeLevelWorkload,
	telescopev1.KubernetesScopeLevel_KUBERNETES_SCOPE_LEVEL_CONTEXT:     datasources.ScopeLevelContext,
	telescopev1.KubernetesScopeLevel_KUBERNETES_SCOPE_LEVEL_NAMESPACE:   datasources.ScopeLevelNamespace,
	telescopev1.KubernetesScopeLevel_KUBERNETES_SCOPE_LEVEL_WORKLOAD:    datasources.ScopeLevelWorkload,
}

func (s *queryService) QueryKubernetesScope(ctx context.Context, req *telescopev1.QueryKubernetesScopeRequest) (*telescopev1.QueryKubernetesScopeResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	level, ok := scopeLevels[req.GetLevel()]
	if !ok {
		return nil, invalidArgument(map[string]string{"level": "unknown value"})
	}
	plan, err := planList(listRequest{
		method: "QueryKubernetesScope",
		size:   req.GetPageSize(),
		token:  req.GetPageToken(),
		params: []string{req.GetSource(), string(level), req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	res, fieldErrs, err := s.query.ReadKubernetesScope(ctx, caller, req.GetSource(), datasources.ScopeListQuery{
		Level: level, Filter: req.GetFilter(), Limit: plan.Page.Limit, Offset: plan.Page.Offset,
	})
	if err != nil {
		return nil, s.readError(ctx, err, nil)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return k })
	}
	out := &telescopev1.QueryKubernetesScopeResponse{MissingContexts: res.MissingContexts}
	for _, e := range res.Entries {
		out.Entries = append(out.Entries, &telescopev1.KubernetesScopeEntry{
			Path: e.Path, Context: e.Context, Namespace: e.Namespace, WorkloadKind: e.WorkloadKind, Workload: e.Workload,
			PodCount: int32(e.Pods), ContainerCount: int32(e.Containers), ContainerNames: e.ContainerNames,
		})
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Entries), res.Total)
	return out, fitsClient(out, "set a smaller page_size")
}

var columnValuesFieldPaths = map[string]string{
	"from":  "start",
	"to":    "end",
	"value": "search",
}

func (s *queryService) QueryColumnValues(ctx context.Context, req *telescopev1.QueryColumnValuesRequest) (*telescopev1.QueryColumnValuesResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	values, fieldErrs, err := s.query.ReadColumnValues(ctx, caller, querydomain.ColumnValuesRequest{
		Source:         req.GetSource(),
		Column:         req.GetColumn(),
		Search:         req.GetSearch(),
		ContextColumns: req.GetContextColumns(),
		Start:          req.GetStart(),
		End:            req.GetEnd(),
	})
	if err != nil {
		return nil, s.readError(ctx, err, columnValuesFieldPaths)
	}
	if len(fieldErrs) > 0 {
		return nil, fieldViolations(fieldErrs, func(k string) string { return pathOr(columnValuesFieldPaths, k) })
	}
	out := &telescopev1.QueryColumnValuesResponse{Incomplete: values.Incomplete, Values: make([]string, len(values.Values))}
	for i, v := range values.Values {
		out.Values[i] = validUTF8(v)
	}
	return out, fitsClient(out, "use search to get fewer values")
}

func (s *queryService) QueryKubernetesStreams(ctx context.Context, req *telescopev1.QueryKubernetesStreamsRequest) (*telescopev1.QueryKubernetesStreamsResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	keys := make([]string, 0, len(req.GetContextColumns()))
	for k := range req.GetContextColumns() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	params := []string{req.GetSource()}
	for _, k := range keys {
		params = append(params, k, req.GetContextColumns()[k])
	}
	plan, err := planList(listRequest{
		method: "QueryKubernetesStreams",
		size:   req.GetPageSize(),
		token:  req.GetPageToken(),
		params: params,
	})
	if err != nil {
		return nil, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return nil, queryErrors.status(ctx, s.logger, err)
	}
	res, err := s.query.ReadKubernetesStreams(ctx, caller, querydomain.StreamsRequest{
		Source: req.GetSource(), ContextColumns: req.GetContextColumns(), Limit: page.Limit, Offset: page.Offset,
	})
	if err != nil {
		return nil, s.readError(ctx, err, nil)
	}
	out := &telescopev1.QueryKubernetesStreamsResponse{PodCount: int32(res.Pods)}
	for _, st := range res.Streams {
		out.Streams = append(out.Streams, &telescopev1.KubernetesStream{
			Context: st.Context, Namespace: st.Namespace, Workload: st.Workload, Pod: st.Pod, Container: st.Container,
			Labels: st.Labels, Annotations: st.Annotations,
		})
	}
	out.NextPageToken, out.TotalSize = plan.next(len(res.Streams), res.Total)
	return out, fitsClient(out, "set a smaller page_size")
}

func (s *queryService) QueryDockerContainers(ctx context.Context, req *telescopev1.QueryDockerContainersRequest) (*telescopev1.QueryDockerContainersResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	plan, err := planList(listRequest{
		method: "QueryDockerContainers",
		size:   req.GetPageSize(),
		token:  req.GetPageToken(),
		params: []string{req.GetSource(), req.GetFilter()},
	})
	if err != nil {
		return nil, err
	}
	page, err := plan.Page.Normalize()
	if err != nil {
		return nil, queryErrors.status(ctx, s.logger, err)
	}
	containers, err := s.query.ReadDockerContainers(ctx, caller, req.GetSource())
	if err != nil {
		return nil, s.readError(ctx, err, nil)
	}
	all := make([]*telescopev1.DockerContainer, len(containers))
	for i, c := range containers {
		all[i] = &telescopev1.DockerContainer{Name: c.Name, ShortId: c.ShortID, State: c.Status, Labels: c.Labels}
	}
	matched, err := keepInMemory(querydomain.DockerContainerFilter, req.GetFilter(), "", all)
	if err != nil {
		return nil, queryErrors.status(ctx, s.logger, err)
	}
	window := pageOf(matched, page)
	out := &telescopev1.QueryDockerContainersResponse{Containers: window}
	out.NextPageToken, out.TotalSize = plan.next(len(window), len(matched))
	return out, fitsClient(out, "set a smaller page_size")
}

var validateFieldPaths = map[string]string{
	"group_by": "group_column",
}

func (s *queryService) ValidateQuery(ctx context.Context, req *telescopev1.ValidateQueryRequest) (*telescopev1.ValidateQueryResponse, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	diags, err := s.query.ValidateQuery(ctx, caller, querydomain.ValidateRequest{
		Source:   req.GetSource(),
		Query:    req.GetQuery(),
		Columns:  req.GetColumns(),
		GroupBy:  req.GetGroupColumn(),
		RawQuery: req.GetRawQuery(),
	})
	if err != nil {
		return nil, queryErrors.status(ctx, s.logger, err)
	}
	return &telescopev1.ValidateQueryResponse{
		Valid:       !datasources.HasErrors(diags),
		Diagnostics: diagnosticsToProto(diags, validateFieldPaths),
	}, nil
}

func (s *queryService) readError(ctx context.Context, err error, paths map[string]string) error {
	var invalid *querydomain.InvalidQueryError
	if errors.As(err, &invalid) {
		return invalidQuery(invalid.Diagnostics, paths)
	}
	return queryErrors.status(ctx, s.logger, err)
}

func specPaths(savedView bool, paths map[string]string) map[string]string {
	if !savedView {
		return paths
	}
	out := make(map[string]string, len(paths))
	for k, v := range paths {
		out[k] = v
	}
	for _, k := range []string{"query", "columns", "raw_query"} {
		out[k] = "saved_view"
	}
	if _, ok := out["group_by"]; !ok {
		out["group_by"] = "saved_view"
	}
	return out
}

func invalidQuery(diags []querydomain.Diagnostic, paths map[string]string) error {
	violations := map[string]string{}
	for _, d := range diags {
		p := pathOr(paths, d.Field)
		violations[p] = joinMessage(violations[p], d.Message)
	}
	fields := make([]string, 0, len(violations))
	for f := range violations {
		fields = append(fields, f)
	}
	sort.Strings(fields)
	bad := &errdetails.BadRequest{}
	for _, f := range fields {
		bad.FieldViolations = append(bad.FieldViolations, &errdetails.BadRequest_FieldViolation{Field: f, Description: violations[f]})
	}
	st, err := status.New(codes.InvalidArgument, "the query is not valid for the source").WithDetails(bad, &telescopev1.QueryDiagnostics{
		Diagnostics: diagnosticsToProto(diags, paths),
	})
	if err != nil {
		return status.Error(codes.InvalidArgument, "the query is not valid for the source")
	}
	return st.Err()
}

func diagnosticsToProto(diags []querydomain.Diagnostic, paths map[string]string) []*telescopev1.QueryDiagnostic {
	out := make([]*telescopev1.QueryDiagnostic, len(diags))
	for i, d := range diags {
		pd := &telescopev1.QueryDiagnostic{
			Field:    pathOr(paths, d.Field),
			Code:     d.Code,
			Message:  d.Message,
			Severity: telescopev1.QueryDiagnosticSeverity_QUERY_DIAGNOSTIC_SEVERITY_ERROR,
		}
		if d.Severity == datasources.SeverityWarning {
			pd.Severity = telescopev1.QueryDiagnosticSeverity_QUERY_DIAGNOSTIC_SEVERITY_WARNING
		}
		if d.Range != nil {
			pd.Range = &telescopev1.TextRange{Start: int32(d.Range.Start), End: int32(d.Range.End)}
		}
		out[i] = pd
	}
	return out
}

func groupValue(g *string) *telescopev1.Value {
	if g == nil {
		return &telescopev1.Value{Kind: &telescopev1.Value_NullValue{NullValue: structpb.NullValue_NULL_VALUE}}
	}
	return stringValue(*g)
}

func logsFingerprint(req *telescopev1.QueryLogsRequest) string {
	params := []string{req.GetSource(), req.GetStart(), req.GetEnd()}
	switch spec := req.GetSpec().(type) {
	case *telescopev1.QueryLogsRequest_SavedView:
		params = append(params, "view", spec.SavedView)
	case *telescopev1.QueryLogsRequest_Query:
		q := spec.Query
		columns := "unset"
		if q.Columns != nil {
			columns = "set:" + q.GetColumns()
		}
		params = append(params, "query", q.GetQuery(), q.GetRawQuery(), columns)
		keys := make([]string, 0, len(q.GetContextColumns()))
		for k := range q.GetContextColumns() {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			params = append(params, k, q.GetContextColumns()[k])
		}
	default:
		params = append(params, "none")
	}
	return fingerprint("QueryLogs", params)
}

func encodeLogsToken(t logsToken) string {
	raw, _ := json.Marshal(t)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeLogsToken(s string) (logsToken, bool) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return logsToken{}, false
	}
	var t logsToken
	if err := json.Unmarshal(raw, &t); err != nil || t.Fingerprint == "" || t.From >= t.To || t.Before <= t.From || t.Before > t.To {
		return logsToken{}, false
	}
	return t, true
}

func valueTypeToProto(t querydomain.ValueType) telescopev1.ValueType {
	switch t {
	case querydomain.TypeString:
		return telescopev1.ValueType_VALUE_TYPE_STRING
	case querydomain.TypeInt:
		return telescopev1.ValueType_VALUE_TYPE_INT
	case querydomain.TypeUint:
		return telescopev1.ValueType_VALUE_TYPE_UINT
	case querydomain.TypeDouble:
		return telescopev1.ValueType_VALUE_TYPE_DOUBLE
	case querydomain.TypeBool:
		return telescopev1.ValueType_VALUE_TYPE_BOOL
	case querydomain.TypeTime:
		return telescopev1.ValueType_VALUE_TYPE_TIME
	case querydomain.TypeBytes:
		return telescopev1.ValueType_VALUE_TYPE_BYTES
	case querydomain.TypeList:
		return telescopev1.ValueType_VALUE_TYPE_LIST
	case querydomain.TypeMap:
		return telescopev1.ValueType_VALUE_TYPE_MAP
	}
	return telescopev1.ValueType_VALUE_TYPE_UNSPECIFIED
}

func warningCodeToProto(c querydomain.WarningCode) telescopev1.QueryWarningCode {
	switch c {
	case querydomain.WarningStreamsFailed:
		return telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED
	case querydomain.WarningTimeGroupTruncated:
		return telescopev1.QueryWarningCode_QUERY_WARNING_CODE_TIME_GROUP_TRUNCATED
	}
	return telescopev1.QueryWarningCode_QUERY_WARNING_CODE_UNSPECIFIED
}

const maxResponseBytes = 4 << 20

func fitsClient(m proto.Message, hint string) error {
	if proto.Size(m) <= maxResponseBytes {
		return nil
	}
	return status.Error(codes.ResourceExhausted, "the response is larger than 4 MiB, the default receive limit of gRPC clients; "+hint)
}
