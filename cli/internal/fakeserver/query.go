package fakeserver

import (
	"context"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const BigUint = uint64(18446744073709551615)

var (
	logStart = time.Date(2026, 3, 29, 0, 59, 59, 0, time.UTC)
	logCols  = []*telescopev1.LogColumn{
		{Name: "time", Type: telescopev1.ValueType_VALUE_TYPE_TIME, SourceType: "DateTime64(9)"},
		{Name: "level", Type: telescopev1.ValueType_VALUE_TYPE_STRING},
		{Name: "message", Type: telescopev1.ValueType_VALUE_TYPE_STRING},
		{Name: "bytes", Type: telescopev1.ValueType_VALUE_TYPE_UINT},
	}
)

func str(s string) *telescopev1.Value {
	return &telescopev1.Value{Kind: &telescopev1.Value_StringValue{StringValue: s}}
}

func logRow(at time.Time, level, message string, n uint64) *telescopev1.LogRow {
	ts := timestamppb.New(at)
	return &telescopev1.LogRow{LogTime: ts, Values: []*telescopev1.Value{
		{Kind: &telescopev1.Value_TimeValue{TimeValue: ts}}, str(level), str(message),
		{Kind: &telescopev1.Value_UintValue{UintValue: n}},
	}}
}

type queries struct {
	telescopev1.UnimplementedQueryServiceServer
	s *Server
}

func (queries) QueryLogs(_ context.Context, req *telescopev1.QueryLogsRequest) (*telescopev1.QueryLogsResponse, error) {
	switch req.GetPageToken() {
	case "":
		return &telescopev1.QueryLogsResponse{Columns: logCols, NextPageToken: "p2", Rows: []*telescopev1.LogRow{
			logRow(logStart.Add(2*time.Second), "error", "disk \x1b[31mfull\x1b[0m", BigUint),
			logRow(logStart.Add(time.Second), "info", "started", 7),
		}}, nil
	case "p2":
		return &telescopev1.QueryLogsResponse{Columns: logCols, Rows: []*telescopev1.LogRow{
			logRow(logStart, "warn", "slow, \"quoted\"", 1),
		}, Warnings: []*telescopev1.QueryWarning{{Code: telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED, Message: "one stream failed"}}}, nil
	}
	return nil, status.Error(codes.InvalidArgument, "the page token belongs to another request")
}

func (q queries) TailLogs(req *telescopev1.TailLogsRequest, stream grpc.ServerStreamingServer[telescopev1.TailLogsResponse]) error {
	q.s.record("/telescope.v1.QueryService/TailLogs req=%s", requestLog(req))
	send := func(tok string, rows ...*telescopev1.LogRow) error {
		return stream.Send(&telescopev1.TailLogsResponse{ResumeToken: tok, Event: &telescopev1.TailLogsResponse_Rows{Rows: &telescopev1.TailRows{Columns: logCols, Rows: rows}}})
	}
	switch req.GetResumeToken() {
	case "":
		if err := send("r1", logRow(logStart, "info", "first", 1)); err != nil {
			return err
		}
		return status.Error(codes.Unavailable, "the server shuts down")
	case "r1":
		if err := send("r2", logRow(logStart.Add(time.Second), "error", "second", 2)); err != nil {
			return err
		}
		if err := stream.Send(&telescopev1.TailLogsResponse{ResumeToken: "r3", Event: &telescopev1.TailLogsResponse_Gap{Gap: &telescopev1.TailGap{
			Reason: telescopev1.TailGapReason_TAIL_GAP_REASON_BYTES_LIMIT, Message: "3 rows over the byte limit", DroppedRows: 3,
		}}}); err != nil {
			return err
		}
		return status.Error(codes.PermissionDenied, "the permission on the source is gone")
	}
	return status.Error(codes.InvalidArgument, "unknown resume token")
}

func (queries) QueryHistogram(_ context.Context, req *telescopev1.QueryHistogramRequest) (*telescopev1.QueryHistogramResponse, error) {
	resp := &telescopev1.QueryHistogramResponse{Step: durationpb.New(time.Minute), Total: 6}
	for i := range 3 {
		resp.BucketTimes = append(resp.BucketTimes, timestamppb.New(logStart.Add(time.Duration(i)*time.Minute)))
	}
	if req.GroupColumn != nil && req.GetGroupColumn() != "" {
		resp.Series = []*telescopev1.HistogramSeries{{Group: str("error"), Counts: []int64{1, 0, 2}}, {Others: true, Counts: []int64{1, 1, 1}}}
	} else {
		resp.Series = []*telescopev1.HistogramSeries{{Counts: []int64{2, 1, 3}}}
	}
	return resp, nil
}

func (queries) QueryFacets(context.Context, *telescopev1.QueryFacetsRequest) (*telescopev1.QueryFacetsResponse, error) {
	return &telescopev1.QueryFacetsResponse{Total: 10, Facets: []*telescopev1.Facet{{Column: "level", Other: 1, Values: []*telescopev1.FacetValue{
		{Value: str("error"), Count: 6}, {Value: str("info"), Count: 3},
	}}}}, nil
}

func (queries) ValidateQuery(_ context.Context, req *telescopev1.ValidateQueryRequest) (*telescopev1.ValidateQueryResponse, error) {
	if strings.Contains(req.GetQuery(), "nosuch") {
		return &telescopev1.ValidateQueryResponse{Diagnostics: []*telescopev1.QueryDiagnostic{{
			Field: "query", Code: "unknown_column", Message: "unknown column nosuch", Severity: telescopev1.QueryDiagnosticSeverity_QUERY_DIAGNOSTIC_SEVERITY_ERROR,
			Range: &telescopev1.TextRange{Start: 0, End: 6},
		}}}, nil
	}
	return &telescopev1.ValidateQueryResponse{Valid: true}, nil
}

func (queries) QueryColumnKeys(context.Context, *telescopev1.QueryColumnKeysRequest) (*telescopev1.QueryColumnKeysResponse, error) {
	return &telescopev1.QueryColumnKeysResponse{SampledRows: 10, Keys: []*telescopev1.ColumnKey{
		{Path: []string{"http", "status"}, FlyqlKey: "body.http.status", Types: []telescopev1.ValueType{telescopev1.ValueType_VALUE_TYPE_INT}, RowCount: 9},
	}}, nil
}

func (queries) QueryColumnValues(context.Context, *telescopev1.QueryColumnValuesRequest) (*telescopev1.QueryColumnValuesResponse, error) {
	return &telescopev1.QueryColumnValuesResponse{Values: []string{"error", "info"}}, nil
}

func (queries) QueryScopeValues(context.Context, *telescopev1.QueryScopeValuesRequest) (*telescopev1.QueryScopeValuesResponse, error) {
	return &telescopev1.QueryScopeValuesResponse{Values: []string{"eu", "us"}, Total: 3}, nil
}

func (queries) QueryKubernetesScope(context.Context, *telescopev1.QueryKubernetesScopeRequest) (*telescopev1.QueryKubernetesScopeResponse, error) {
	return &telescopev1.QueryKubernetesScopeResponse{TotalSize: 1, Entries: []*telescopev1.KubernetesScopeEntry{
		{Path: "prod:payments:api:*", Context: "prod", Namespace: "payments", WorkloadKind: "Deployment", Workload: "api", PodCount: 2, ContainerCount: 2},
	}}, nil
}

func (queries) QueryKubernetesStreams(context.Context, *telescopev1.QueryKubernetesStreamsRequest) (*telescopev1.QueryKubernetesStreamsResponse, error) {
	return &telescopev1.QueryKubernetesStreamsResponse{TotalSize: 1, PodCount: 1, Streams: []*telescopev1.KubernetesStream{
		{Context: "prod", Namespace: "payments", Workload: "api", Pod: "api-1", Container: "app"},
	}}, nil
}

func (queries) QueryDockerContainers(context.Context, *telescopev1.QueryDockerContainersRequest) (*telescopev1.QueryDockerContainersResponse, error) {
	return &telescopev1.QueryDockerContainersResponse{TotalSize: 1, Containers: []*telescopev1.DockerContainer{{Name: "web", ShortId: "abc123def456", State: "running"}}}, nil
}

func (s *Server) authorizeStream(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
	md, _ := metadata.FromIncomingContext(ss.Context())
	got := md.Get("authorization")
	ok := false
	if len(got) == 1 {
		token := strings.TrimPrefix(got[0], "Bearer ")
		s.mu.Lock()
		ok = token == Token || s.access[token] != nil && !s.access[token].revoked
		s.mu.Unlock()
	}
	if !ok {
		return status.Error(codes.Unauthenticated, "authentication required")
	}
	return handler(srv, ss)
}
