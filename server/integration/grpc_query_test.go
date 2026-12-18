package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	"github.com/iamtelescope/telescope/api/client/service/query"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const fakeLogsKind = "logfake"

var fakeLogsBase = time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)

type fakeLogs struct {
	datasources.DataSource
	rows []datasources.Row
}

var errFakeDataSource = errors.New("Code: 241. DB::Exception: Memory limit exceeded")

func (f *fakeLogs) FetchData(_ context.Context, _ datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	windows := []datasources.ReadWindow{{Range: in.Range, Took: time.Second, Rows: 1, Failed: in.Query == "data_source_fails"}}
	if in.WithSQL {
		windows[0].Queries = []datasources.SentQuery{{ID: "fake-query-id", SQL: "SELECT fake_logs"}}
	}
	if in.Query == "data_source_fails" {
		return datasources.ReadResult{Windows: windows}, nil, errFakeDataSource
	}
	out := []datasources.Row{}
	for _, r := range f.rows {
		if in.Range.Contains(r.Time) {
			out = append(out, r)
		}
	}
	if in.Limit > 0 && len(out) > in.Limit {
		out = out[:in.Limit]
	}
	res := datasources.ReadResult{
		Windows: windows,
		Columns: []datasources.Column{
			{Name: "n", Type: "UInt64"},
			{Name: "level", Type: "LowCardinality(String)"},
			{Name: "body", Type: "String", JSONString: true},
		},
		Rows: out,
	}
	if in.Query == "huge_at_start" {
		mb := strings.Repeat("x", 1_000_000)
		res.Rows = nil
		for i := range 4 {
			res.Rows = append(res.Rows, datasources.Row{Time: fakeLogsBase, Values: []any{uint64(i), "info", mb}})
		}
	}
	if in.Query == "colliding_keys" {
		res.Rows = nil
		for i := range 700 {
			m := make(map[string]any, 64)
			for k := range 64 {
				m[string([]byte{0x80 + byte(k)})] = nil
			}
			at := fakeLogsBase.Add(-time.Duration(i) * time.Millisecond)
			if in.Range.Contains(at) {
				res.Rows = append(res.Rows, datasources.Row{Time: at, Values: []any{uint64(i), m, "{}"}})
			}
		}
		if in.Limit > 0 && len(res.Rows) > in.Limit {
			res.Rows = res.Rows[:in.Limit]
		}
	}
	if in.Query == "two_big" {
		body := strings.Repeat("x", 1_745_000)
		res.Rows = []datasources.Row{
			{Time: fakeLogsBase, Values: []any{uint64(1), body, "{}"}},
			{Time: fakeLogsBase.Add(-time.Millisecond), Values: []any{uint64(2), body, "{}"}},
		}
	}
	if in.Query == "huge_invalid_utf8" {
		half := strings.Repeat("a\xff", 600_000)
		res.Rows = []datasources.Row{
			{Time: fakeLogsBase, Values: []any{uint64(1), half, "{}"}},
			{Time: fakeLogsBase.Add(-time.Millisecond), Values: []any{uint64(2), half, "{}"}},
		}
	}
	if in.Query == "invalid_utf8" {
		bad := make([]datasources.Row, len(res.Rows))
		for i, r := range res.Rows {
			bad[i] = datasources.Row{Time: r.Time, Values: []any{r.Values[0], "bad\xffbyte", r.Values[2]}}
		}
		res.Rows = bad
	}
	if in.Query == "streams_failed" {
		res.Failures = datasources.StreamFailures{Attempted: 2, Failed: 1, FirstError: "pod-b: gone"}
	}
	if in.Query == "matches_nothing" {
		res.Rows = nil
	}
	return res, nil, nil
}

func (f *fakeLogs) FetchGraphData(ctx context.Context, _ datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
	datasources.RecordQuery(ctx, func() datasources.SentQuery {
		return datasources.SentQuery{ID: "fake-query-id", SQL: "SELECT fake_graph"}
	})
	if in.Query == "data_source_fails" {
		return datasources.Histogram{}, nil, errFakeDataSource
	}
	column := map[string]int{"n": 0, "level": 1}
	idx, known := column[in.GroupBy]
	if in.GroupBy != "" && !known {
		return datasources.Histogram{}, datasources.FieldErrors{"group_by": "Source have no '" + in.GroupBy + "' column"}, nil
	}
	counter := datasources.NewHistogramCounter(in, in.GroupBy != "")
	for _, r := range f.rows {
		if !in.Range.Contains(r.Time) || in.Query == "matches_nothing" {
			continue
		}
		var group *string
		if in.GroupBy != "" {
			group = datasources.GroupLabel(r.Values[idx])
			if in.Query == "invalid_utf8" {
				bad := "bad\xffgroup"
				group = &bad
			}
		}
		counter.Add(r.Time, group)
	}
	var failures datasources.StreamFailures
	if in.Query == "streams_failed" {
		failures = datasources.StreamFailures{Attempted: 2, Failed: 1, FirstError: "pod-b: gone"}
	}
	return counter.Histogram(failures), nil, nil
}

func init() {
	groups := []int{1, 3, 1, 4, 2, 1, 3}
	var rows []datasources.Row
	n := uint64(0)
	for g, size := range groups {
		t := fakeLogsBase.Add(-time.Duration(g) * time.Second)
		for i := 0; i < size; i++ {
			n++
			level := "info"
			if n%4 == 0 {
				level = ""
			}
			rows = append(rows, datasources.Row{Time: t, Values: []any{
				n, level, fmt.Sprintf(`{"user": {"id": %d}}`, n),
			}})
		}
	}
	rows[0].Values[0] = uint64(18446744073709551615)
	datasources.Register(fakeLogsKind, &fakeLogs{rows: rows})
}

type queryFixture struct {
	src      string
	srcID    int64
	query    telescopev1.QueryServiceClient
	views    telescopev1.SavedViewServiceClient
	adminCtx context.Context
}

func newQueryFixture(t *testing.T) queryFixture {
	t.Helper()
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.UniqueSlug(t, "logs")
	srcID := testutil.CreateSource(t, s, fakeLogsKind, src, &connID)
	testutil.SetSourceConfig(t, s, src, "t", fakeLogsColumns, `{}`)
	_, ctx := grpcAdmin(t, s)
	return queryFixture{
		src:      src,
		srcID:    srcID,
		query:    telescopev1.NewQueryServiceClient(g.Conn),
		views:    telescopev1.NewSavedViewServiceClient(g.Conn),
		adminCtx: ctx,
	}
}

func fakeWindow() (string, string) {
	return fakeLogsBase.Add(-time.Hour).Format(time.RFC3339), fakeLogsBase.Add(time.Second).Format(time.RFC3339)
}

func TestGRPCQueryLogs_PagesWithoutLossOrDuplicates(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	req := &telescopev1.QueryLogsRequest{
		Source:   f.src,
		Spec:     &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level, body.user.id as uid")}},
		Start:    start,
		End:      end,
		PageSize: 4,
	}

	var ns []uint64
	pages := 0
	for {
		resp, err := f.query.QueryLogs(f.adminCtx, req)
		require.NoError(t, err)
		pages++
		require.Len(t, resp.GetColumns(), 3)
		for _, r := range resp.GetRows() {
			ns = append(ns, r.GetValues()[0].GetUintValue())
		}
		if pages == 1 {
			want := []*telescopev1.LogColumn{
				{Name: "n", Type: telescopev1.ValueType_VALUE_TYPE_UINT, SourceType: "UInt64"},
				{Name: "level", Type: telescopev1.ValueType_VALUE_TYPE_STRING, SourceType: "LowCardinality(String)"},
				{Name: "uid", Type: telescopev1.ValueType_VALUE_TYPE_UNSPECIFIED},
			}
			for i, c := range want {
				assert.True(t, proto.Equal(c, resp.GetColumns()[i]), "column %d: %v", i, resp.GetColumns()[i])
			}
			first := resp.GetRows()[0]
			assert.Equal(t, uint64(18446744073709551615), first.GetValues()[0].GetUintValue(), "UInt64 arrives whole")
			assert.Equal(t, fakeLogsBase, first.GetLogTime().AsTime())
		}
		if resp.GetNextPageToken() == "" {
			break
		}
		require.Less(t, pages, 20, "paging must end")
		req.PageToken = resp.GetNextPageToken()
	}

	want := []uint64{18446744073709551615}
	for n := uint64(2); n <= 15; n++ {
		want = append(want, n)
	}
	assert.Equal(t, want, ns)
	assert.Greater(t, pages, 2)
}

func TestGRPCQueryLogs_TokenIsBoundToTheRequest(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	req := &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end, PageSize: 2,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
	}
	resp, err := f.query.QueryLogs(f.adminCtx, req)
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetNextPageToken())

	req.PageToken = resp.GetNextPageToken()
	req.GetQuery().Query = "level = 'error'"
	_, err = f.query.QueryLogs(f.adminCtx, req)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	req.GetQuery().Query = ""
	req.PageToken = "garbage"
	_, err = f.query.QueryLogs(f.adminCtx, req)
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestGRPCQueryLogs_Rights(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	start, end := fakeWindow()
	req := func(raw string) *telescopev1.QueryLogsRequest {
		return &telescopev1.QueryLogsRequest{
			Source: f.src, Start: start, End: end,
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), RawQuery: raw}},
		}
	}

	_, nobody := grpcNobody(t, s)
	_, err := f.query.QueryLogs(nobody, req(""))
	assert.Equal(t, codes.NotFound, status.Code(err), "no read: the source looks missing")

	viewer, viewerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, viewer.ID, rbac.RoleSourceViewer)
	_, err = f.query.QueryLogs(viewerCtx, req(""))
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "read without use")

	reader, readerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, reader.ID, rbac.RoleSourceUser)
	_, err = f.query.QueryLogs(readerCtx, req(""))
	require.NoError(t, err)
	_, err = f.query.QueryLogs(readerCtx, req("1 = 1"))
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a raw query needs raw_query")

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Spec: &telescopev1.QueryLogsRequest_SavedView{SavedView: "no-such-view"},
	})
	assert.Equal(t, codes.NotFound, status.Code(err))

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{Source: "no-such-source",
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{}}})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCQueryLogs_SavedView(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	view, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: &telescopev1.SavedView{
		Name:    "numbers",
		Scope:   telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Columns: proto.String("n as number"),
		Start:   start,
		End:     end,
	}})
	require.NoError(t, err)

	req := &telescopev1.QueryLogsRequest{
		Source:   f.src,
		Spec:     &telescopev1.QueryLogsRequest_SavedView{SavedView: view.GetSlug()},
		PageSize: 3,
	}
	resp, err := f.query.QueryLogs(f.adminCtx, req)
	require.NoError(t, err)
	require.Len(t, resp.GetColumns(), 1)
	assert.Equal(t, "number", resp.GetColumns()[0].GetName(), "the view's columns")
	assert.Len(t, resp.GetRows(), 4, "1 + a group of 3 at the boundary")
	require.NotEmpty(t, resp.GetNextPageToken())

	_, err = f.views.UpdateSavedView(f.adminCtx, &telescopev1.UpdateSavedViewRequest{
		Source:     f.src,
		SavedView:  &telescopev1.SavedView{Slug: view.GetSlug(), Columns: proto.String("level")},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"columns"}},
	})
	require.NoError(t, err)

	req.PageToken = resp.GetNextPageToken()
	_, err = f.query.QueryLogs(f.adminCtx, req)
	assert.Equal(t, codes.Aborted, status.Code(err), "the view changed while paging")

	req.PageToken = ""
	resp, err = f.query.QueryLogs(f.adminCtx, req)
	require.NoError(t, err)
	assert.Equal(t, "level", resp.GetColumns()[0].GetName())
}

func TestGRPCQueryLogs_SavedViewOutOfBounds(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	start, end := fakeWindow()
	view, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: &telescopev1.SavedView{
		Name:  "far",
		Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Start: start,
		End:   end,
	}})
	require.NoError(t, err)

	far := time.Date(2611, 6, 23, 10, 20, 0, 0, time.UTC).UnixMilli()
	testutil.PatchSavedViewData(t, s, f.src, view.GetSlug(),
		fmt.Sprintf(`{"from": %d, "to": %d}`, far, far+60_000))

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Spec: &telescopev1.QueryLogsRequest_SavedView{SavedView: view.GetSlug()},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err), "a view saved before the bounds existed is refused when run")
	assert.Contains(t, violations(t, err), "start")
	assert.Contains(t, violations(t, err), "end")

	_, err = f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Spec: &telescopev1.QueryHistogramRequest_SavedView{SavedView: view.GetSlug()},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestGRPCSavedView_YearOneIsATimeNotAnOmission(t *testing.T) {
	f := newQueryFixture(t)
	_, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: &telescopev1.SavedView{
		Name:  "year one",
		Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Start: "0001-01-01T00:00:00Z",
		End:   "now",
	}})
	require.Equal(t, codes.InvalidArgument, status.Code(err), "an explicit 0001-01-01 is refused, not saved as an omitted start")
	assert.Contains(t, violations(t, err), "saved_view.start")
}

func TestGRPCQueryLogs_DefaultsAndErrors(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	testutil.SetSourceDefaultColumns(t, s, f.src, `["level", "n"]`)
	start, end := fakeWindow()

	resp, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{}},
	})
	require.NoError(t, err)
	require.Len(t, resp.GetColumns(), 2)
	assert.Equal(t, "level", resp.GetColumns()[0].GetName(), "no columns: the source's default columns")
	assert.Empty(t, resp.GetNextPageToken(), "15 rows fit in the default page of 100")
	assert.Len(t, resp.GetRows(), 15)

	resp, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "streams_failed"}},
	})
	require.NoError(t, err)
	require.Len(t, resp.GetWarnings(), 1)
	assert.Equal(t, telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED, resp.GetWarnings()[0].GetCode())

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: "yesterday",
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "start")

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, PageSize: 10001,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
	})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "page_size")

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{Source: f.src})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "spec")
}

func TestGRPCQuery_DataSourceFailureIsMarked(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()

	_, logsErr := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "data_source_fails"}},
	})
	_, histErr := f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{Query: "data_source_fails"}},
	})
	for name, err := range map[string]error{"QueryLogs": logsErr, "QueryHistogram": histErr} {
		require.Equal(t, codes.Unavailable, status.Code(err), name)
		assert.Equal(t, errFakeDataSource.Error(), status.Convert(err).Message(), name+": the data source's own error")
		info := errorInfo(err)
		require.NotNil(t, info, name)
		assert.Equal(t, telescopev1.ErrorReason_DATA_SOURCE_ERROR.String(), info.GetReason(), name)
	}
}

func histogramWindow() (string, string) {
	return fakeLogsBase.Add(-10 * time.Second).Format(time.RFC3339), fakeLogsBase.Add(time.Second).Format(time.RFC3339)
}

func TestGRPCQueryHistogram_DenseCounts(t *testing.T) {
	f := newQueryFixture(t)
	start, end := histogramWindow()
	resp, err := f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Step: durationpb.New(time.Second),
	})
	require.NoError(t, err)
	assert.Equal(t, time.Second, resp.GetStep().AsDuration())
	require.Len(t, resp.GetBucketTimes(), 11)
	assert.Equal(t, fakeLogsBase.Add(-10*time.Second), resp.GetBucketTimes()[0].AsTime())
	assert.Equal(t, fakeLogsBase, resp.GetBucketTimes()[10].AsTime())
	require.Len(t, resp.GetSeries(), 1)
	assert.Nil(t, resp.GetSeries()[0].GetGroup(), "one series has no group")
	assert.Equal(t, []int64{0, 0, 0, 0, 3, 1, 2, 4, 1, 3, 1}, resp.GetSeries()[0].GetCounts())
	assert.Equal(t, int64(15), resp.GetTotal())
	assert.Empty(t, resp.GetWarnings())

	resp, err = f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{Query: "streams_failed"}},
		GroupColumn: proto.String("level"),
	})
	require.NoError(t, err)
	assert.Equal(t, 50*time.Millisecond, resp.GetStep().AsDuration(), "11s / 150 = 73ms, rounded to 50ms")
	assert.Len(t, resp.GetBucketTimes(), 220)
	require.Len(t, resp.GetSeries(), 2)
	_, isNull := resp.GetSeries()[0].GetGroup().GetKind().(*telescopev1.Value_NullValue)
	assert.True(t, isNull, "an empty level is a null group, and it comes first")
	assert.Equal(t, "info", resp.GetSeries()[1].GetGroup().GetStringValue())
	var nulls, infos int64
	for i := range resp.GetBucketTimes() {
		nulls += resp.GetSeries()[0].GetCounts()[i]
		infos += resp.GetSeries()[1].GetCounts()[i]
	}
	assert.Equal(t, int64(3), nulls, "n = 4, 8, 12")
	assert.Equal(t, int64(12), infos)
	require.Len(t, resp.GetWarnings(), 1)
	assert.Equal(t, telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED, resp.GetWarnings()[0].GetCode())
}

func TestGRPCQueryHistogram_WholeWindowAndOthers(t *testing.T) {
	f := newQueryFixture(t)
	start, end := histogramWindow()
	resp, err := f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		GroupColumn: proto.String("level"),
		WholeWindow: true,
		MaxGroups:   proto.Int32(1),
	})
	require.NoError(t, err)
	assert.Equal(t, 11*time.Second, resp.GetStep().AsDuration(), "the step is the window")
	require.Len(t, resp.GetBucketTimes(), 1)
	assert.Equal(t, fakeLogsBase.Add(-10*time.Second), resp.GetBucketTimes()[0].AsTime())
	require.Len(t, resp.GetSeries(), 2)
	assert.Equal(t, "info", resp.GetSeries()[0].GetGroup().GetStringValue())
	assert.False(t, resp.GetSeries()[0].GetOthers())
	assert.Equal(t, []int64{12}, resp.GetSeries()[0].GetCounts())
	assert.True(t, resp.GetSeries()[1].GetOthers(), "the rows with no level are past the one group asked for")
	assert.Nil(t, resp.GetSeries()[1].GetGroup())
	assert.Equal(t, []int64{3}, resp.GetSeries()[1].GetCounts())
	assert.Equal(t, int64(15), resp.GetTotal())

	resp, err = f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		WholeWindow: true,
	})
	require.NoError(t, err)
	require.Len(t, resp.GetSeries(), 1)
	assert.Equal(t, []int64{15}, resp.GetSeries()[0].GetCounts())

	bad := []struct {
		name  string
		req   *telescopev1.QueryHistogramRequest
		field string
	}{
		{"whole window with a step", &telescopev1.QueryHistogramRequest{WholeWindow: true, Step: durationpb.New(time.Second)}, "step"},
		{"no groups", &telescopev1.QueryHistogramRequest{MaxGroups: proto.Int32(0)}, "max_groups"},
		{"too many groups", &telescopev1.QueryHistogramRequest{MaxGroups: proto.Int32(1001)}, "max_groups"},
	}
	for _, c := range bad {
		c.req.Source, c.req.Start, c.req.End = f.src, start, end
		c.req.Spec = &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}}
		_, err := f.query.QueryHistogram(f.adminCtx, c.req)
		require.Equal(t, codes.InvalidArgument, status.Code(err), c.name)
		assert.Contains(t, violations(t, err), c.field, c.name)
	}
}

func TestGRPCQueryHistogram_SavedViewGroup(t *testing.T) {
	f := newQueryFixture(t)
	start, end := histogramWindow()
	view, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: &telescopev1.SavedView{
		Name:             "by level",
		Scope:            telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL,
		Start:            start,
		End:              end,
		GraphGroupColumn: proto.String("level"),
	}})
	require.NoError(t, err)
	req := &telescopev1.QueryHistogramRequest{
		Source: f.src,
		Spec:   &telescopev1.QueryHistogramRequest_SavedView{SavedView: view.GetSlug()},
	}

	resp, err := f.query.QueryHistogram(f.adminCtx, req)
	require.NoError(t, err)
	assert.Len(t, resp.GetSeries(), 2, "the view's group column")

	req.GroupColumn = proto.String("")
	resp, err = f.query.QueryHistogram(f.adminCtx, req)
	require.NoError(t, err)
	require.Len(t, resp.GetSeries(), 1, "empty: one series")
	assert.Nil(t, resp.GetSeries()[0].GetGroup())
	assert.Equal(t, int64(15), resp.GetTotal())
}

func TestGRPCQueryHistogram_RightsAndErrors(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	start, end := fakeWindow()
	req := func(raw string) *telescopev1.QueryHistogramRequest {
		return &telescopev1.QueryHistogramRequest{
			Source: f.src, Start: start, End: end,
			Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{RawQuery: raw}},
		}
	}

	_, nobody := grpcNobody(t, s)
	_, err := f.query.QueryHistogram(nobody, req(""))
	assert.Equal(t, codes.NotFound, status.Code(err))

	viewer, viewerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, viewer.ID, rbac.RoleSourceViewer)
	_, err = f.query.QueryHistogram(viewerCtx, req(""))
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	reader, readerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, reader.ID, rbac.RoleSourceUser)
	_, err = f.query.QueryHistogram(readerCtx, req(""))
	require.NoError(t, err)
	_, err = f.query.QueryHistogram(readerCtx, req("1 = 1"))
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	tooFine := req("")
	tooFine.Step = durationpb.New(time.Second)
	_, err = f.query.QueryHistogram(f.adminCtx, tooFine)
	require.Equal(t, codes.InvalidArgument, status.Code(err), "3601 intervals")
	assert.Contains(t, violations(t, err), "step")

	negative := req("")
	negative.Step = durationpb.New(-time.Second)
	_, err = f.query.QueryHistogram(f.adminCtx, negative)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "step")

	for _, column := range []string{"level|upper", "nope"} {
		bad := req("")
		bad.GroupColumn = proto.String(column)
		_, err = f.query.QueryHistogram(f.adminCtx, bad)
		require.Equal(t, codes.InvalidArgument, status.Code(err), column)
		assert.Contains(t, violations(t, err), "group_column", column)
	}
}

const fakeLogsColumns = `{"n": {"type": "UInt64", "group_by": true}, "level": {"type": "LowCardinality(String)", "group_by": true}, "body": {"type": "String", "jsonstring": true},
	"data_source_fails": {"type": "bool"}, "huge_at_start": {"type": "bool"}, "colliding_keys": {"type": "bool"}, "two_big": {"type": "bool"},
	"huge_invalid_utf8": {"type": "bool"}, "invalid_utf8": {"type": "bool"}, "streams_failed": {"type": "bool"}, "matches_nothing": {"type": "bool"}}`

func TestGRPCQueryColumnKeys(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	testutil.SetSourceConfig(t, s, f.src, "t", fakeLogsColumns, `{}`)
	start, end := fakeWindow()
	req := func() *telescopev1.QueryColumnKeysRequest {
		return &telescopev1.QueryColumnKeysRequest{Source: f.src, Column: "body", Start: start, End: end}
	}

	resp, err := f.query.QueryColumnKeys(f.adminCtx, req())
	require.NoError(t, err)
	assert.Equal(t, int32(15), resp.GetSampledRows())
	assert.False(t, resp.GetTruncated())
	require.Len(t, resp.GetKeys(), 1)
	key := resp.GetKeys()[0]
	assert.Equal(t, []string{"user", "id"}, key.GetPath())
	assert.Equal(t, "body.user.id", key.GetFlyqlKey())
	assert.Equal(t, []telescopev1.ValueType{telescopev1.ValueType_VALUE_TYPE_INT}, key.GetTypes())
	assert.Equal(t, int32(15), key.GetRowCount())

	small := req()
	small.SampleSize = 4
	resp, err = f.query.QueryColumnKeys(f.adminCtx, small)
	require.NoError(t, err)
	assert.Equal(t, int32(4), resp.GetSampledRows(), "only the newest rows are looked at")

	failed := req()
	failed.Query = "streams_failed"
	resp, err = f.query.QueryColumnKeys(f.adminCtx, failed)
	require.NoError(t, err)
	require.Len(t, resp.GetWarnings(), 1)
	assert.Equal(t, telescopev1.QueryWarningCode_QUERY_WARNING_CODE_STREAMS_FAILED, resp.GetWarnings()[0].GetCode())

	for column, want := range map[string]string{
		"level": `The "level" column holds LowCardinality(String), not JSON or a Map.`,
		"nope":  `The source has no "nope" column.`,
		"":      "This field may not be blank.",
	} {
		bad := req()
		bad.Column = column
		_, err = f.query.QueryColumnKeys(f.adminCtx, bad)
		require.Equal(t, codes.InvalidArgument, status.Code(err), column)
		assert.Equal(t, want, violations(t, err)["column"], column)
	}

	for _, size := range []int32{-1, 10001} {
		bad := req()
		bad.SampleSize = size
		_, err = f.query.QueryColumnKeys(f.adminCtx, bad)
		require.Equal(t, codes.InvalidArgument, status.Code(err), size)
		assert.Contains(t, violations(t, err), "sample_size", size)
	}

	reversed := req()
	reversed.Start, reversed.End = end, start
	_, err = f.query.QueryColumnKeys(f.adminCtx, reversed)
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	assert.Contains(t, violations(t, err), "start")

	_, err = f.query.QueryColumnKeys(f.adminCtx, &telescopev1.QueryColumnKeysRequest{Source: "no-such-source", Column: "body"})
	assert.Equal(t, codes.NotFound, status.Code(err))

	_, nobody := grpcNobody(t, s)
	_, err = f.query.QueryColumnKeys(nobody, req())
	assert.Equal(t, codes.NotFound, status.Code(err), "without read the source is not there")

	viewer, viewerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, viewer.ID, rbac.RoleSourceViewer)
	_, err = f.query.QueryColumnKeys(viewerCtx, req())
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "read without use cannot look at rows")

	reader, readerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, reader.ID, rbac.RoleSourceUser)
	_, err = f.query.QueryColumnKeys(readerCtx, req())
	assert.NoError(t, err)
}

func TestGoClient_AgainstTheServer(t *testing.T) {
	f := newQueryFixture(t)
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := client.NewFromConn(g.Conn)
	start, end := fakeWindow()

	var ns []uint64
	for row, err := range c.Query.LogsAll(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end, PageSize: 4,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level")}},
	}) {
		require.NoError(t, err)
		n, ok := row.Get("n")
		require.True(t, ok)
		ns = append(ns, n.(uint64))
	}
	require.Len(t, ns, 15, "every row, across pages, once")
	assert.Equal(t, uint64(18446744073709551615), ns[0])

	var incomplete *query.IncompleteError
	for _, err := range c.Query.LogsAll(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "streams_failed"}},
	}) {
		if err != nil {
			require.ErrorAs(t, err, &incomplete)
		}
	}
	require.NotNil(t, incomplete, "a warning ends the loop as an error")

	testutil.SetSourceConfig(t, s, f.src, "t", fakeLogsColumns, `{}`)
	keys, err := c.Query.ColumnKeys(f.adminCtx, &telescopev1.QueryColumnKeysRequest{Source: f.src, Column: "body", Start: start, End: end})
	require.NoError(t, err)
	require.Len(t, keys.GetKeys(), 1)
	assert.Equal(t, "body.user.id", keys.GetKeys()[0].GetFlyqlKey())

	listed := 0
	for conn, err := range c.Connections.ListAll(f.adminCtx, &telescopev1.ListConnectionsRequest{PageSize: 1}) {
		require.NoError(t, err)
		require.NotEmpty(t, conn.GetSlug())
		listed++
	}
	page, err := c.Connections.List(f.adminCtx, &telescopev1.ListConnectionsRequest{PageSize: 1})
	require.NoError(t, err)
	assert.Equal(t, int(page.GetTotalSize()), listed, "ListAll walks every page of one item")

	_, err = c.Query.Logs(f.adminCtx, &telescopev1.QueryLogsRequest{Source: f.src, Start: "yesterday",
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}}})
	var e *client.Error
	require.ErrorAs(t, err, &e)
	assert.ErrorIs(t, err, client.ErrInvalidArgument)
	assert.Contains(t, e.Fields, "start")

	_, err = c.Query.Logs(f.adminCtx, &telescopev1.QueryLogsRequest{Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "data_source_fails"}}})
	assert.ErrorIs(t, err, client.ErrDataSource)

	_, err = c.Query.Logs(f.adminCtx, &telescopev1.QueryLogsRequest{Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "nope = 1"}}})
	require.ErrorAs(t, err, &e)
	require.Len(t, e.Diagnostics, 1)
	assert.Equal(t, "unknown_column", e.Diagnostics[0].GetCode())

	checked, err := c.Query.Validate(f.adminCtx, &telescopev1.ValidateQueryRequest{Source: f.src, Query: "nope = 1"})
	require.NoError(t, err)
	assert.False(t, checked.GetValid())

	_, err = c.Sources.Get(f.adminCtx, &telescopev1.GetSourceRequest{Slug: "no-such-source"})
	assert.ErrorIs(t, err, client.ErrNotFound)
}

func TestGRPCQueryLogs_APageAtTheWindowStartEnds(t *testing.T) {
	f := newQueryFixture(t)
	req := &telescopev1.QueryLogsRequest{
		Source:   f.src,
		Spec:     &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
		Start:    fakeLogsBase.Format(time.RFC3339Nano),
		End:      fakeLogsBase.Add(time.Second).Format(time.RFC3339Nano),
		PageSize: 1,
	}
	resp, err := f.query.QueryLogs(f.adminCtx, req)
	require.NoError(t, err)
	require.Len(t, resp.GetRows(), 1, "the row exactly at start")
	assert.Empty(t, resp.GetNextPageToken(), "no continuation the server would refuse")
}

func TestGRPCQueryLogs_InvalidUTF8DoesNotBreakThePage(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	resp, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end, PageSize: 3,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level"), Query: "invalid_utf8"}},
	})
	require.NoError(t, err, "one bad byte must not fail the whole page")
	require.NotEmpty(t, resp.GetRows())
	assert.Equal(t, "bad\uFFFDbyte", resp.GetRows()[0].GetValues()[1].GetStringValue())
}

func TestGRPCQueryLogs_AByteCutPageAtTheWindowStartEnds(t *testing.T) {
	f := newQueryFixture(t)
	resp, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: fakeLogsBase.Format(time.RFC3339Nano), End: fakeLogsBase.Add(time.Second).Format(time.RFC3339Nano), PageSize: 10,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, body"), Query: "huge_at_start"}},
	})
	require.NoError(t, err)
	require.NotEmpty(t, resp.GetRows())
	assert.NotEmpty(t, resp.GetWarnings(), "the cut group is reported")
	assert.Empty(t, resp.GetNextPageToken(), "and the page is the last: no token the server would refuse")
}

func TestGRPCQuery_InvalidUTF8InLabelsAndLargePages(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	hist, err := f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end, GroupColumn: proto.String("level"),
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{Query: "invalid_utf8"}},
	})
	require.NoError(t, err, "a group label with a bad byte must not fail the histogram")
	require.NotEmpty(t, hist.GetSeries())
	assert.Equal(t, "bad\uFFFDgroup", hist.GetSeries()[0].GetGroup().GetStringValue())

	resp, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end, PageSize: 10,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level"), Query: "huge_invalid_utf8"}},
	})
	require.NoError(t, err, "a page is sized as it is sent, so it stays under the client's 4 MB")
	assert.Len(t, resp.GetRows(), 1)
	assert.NotEmpty(t, resp.GetNextPageToken())
}

func TestGRPCQueryLogs_CollidingKeysStayInsideThePage(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	resp, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end, PageSize: 700,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level"), Query: "colliding_keys"}},
	})
	require.NoError(t, err, "64 invalid keys meeting in one map must not swell the page past the client's limit")
	require.Len(t, resp.GetRows(), 700)
	keys := resp.GetRows()[0].GetValues()[1].GetMapValue().GetValues()
	assert.Len(t, keys, 64, "every key kept")
	assert.Contains(t, keys, "\uFFFD#64")
}

func TestGRPCQueryLogs_ColumnNamesFitThePage(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()
	ask := func(columns string) (*telescopev1.QueryLogsResponse, error) {
		return f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
			Source: f.src, Start: start, End: end, PageSize: 10,
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String(columns), Query: "two_big"}},
		})
	}

	_, err := ask("level as " + strings.Repeat("n", 900_000))
	require.Equal(t, codes.InvalidArgument, status.Code(err), "a 900 KB column list is refused, not sent in an oversized page")
	assert.Contains(t, violations(t, err)["query.columns"], "at most")

	resp, err := ask("level as " + strings.Repeat("n", 15_000))
	require.NoError(t, err, "the output name is counted, so the page stays under the client's limit")
	assert.Len(t, resp.GetRows(), 1)
	assert.NotEmpty(t, resp.GetNextPageToken())
	assert.Less(t, proto.Size(resp), 4<<20)
}

func queryDiagnostics(t *testing.T, err error) []*telescopev1.QueryDiagnostic {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code(), "%v", err)
	for _, d := range st.Details() {
		if q, ok := d.(*telescopev1.QueryDiagnostics); ok {
			return q.GetDiagnostics()
		}
	}
	t.Fatalf("no QueryDiagnostics in %v", err)
	return nil
}

func TestGRPCValidateQuery(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)

	resp, err := f.query.ValidateQuery(f.adminCtx, &telescopev1.ValidateQueryRequest{
		Source: f.src, Query: "level = 'info' and body.user.id > 3", Columns: "n, body.user.id as uid", GroupColumn: "level",
	})
	require.NoError(t, err)
	assert.True(t, resp.GetValid())
	assert.Empty(t, resp.GetDiagnostics())

	resp, err = f.query.ValidateQuery(f.adminCtx, &telescopev1.ValidateQueryRequest{Source: f.src, Query: "data_source_fails"})
	require.NoError(t, err, "the source is not read")
	assert.True(t, resp.GetValid())

	resp, err = f.query.ValidateQuery(f.adminCtx, &telescopev1.ValidateQueryRequest{
		Source: f.src, Query: "nope = 1", Columns: "n|nope", GroupColumn: "level|upper", RawQuery: "1 = 1",
	})
	require.NoError(t, err)
	assert.False(t, resp.GetValid())
	got := map[string]string{}
	for _, d := range resp.GetDiagnostics() {
		got[d.GetField()] = d.GetCode()
		assert.Equal(t, telescopev1.QueryDiagnosticSeverity_QUERY_DIAGNOSTIC_SEVERITY_ERROR, d.GetSeverity(), d.GetField())
	}
	assert.Equal(t, map[string]string{
		"query":        "unknown_column",
		"columns":      "unknown_transformer",
		"group_column": "group_column_transform",
		"raw_query":    "raw_query_not_supported",
	}, got)
	first := resp.GetDiagnostics()[0]
	require.NotNil(t, first.GetRange())
	assert.Equal(t, int32(0), first.GetRange().GetStart())
	assert.Equal(t, int32(4), first.GetRange().GetEnd())

	_, err = f.query.ValidateQuery(f.adminCtx, &telescopev1.ValidateQueryRequest{Source: "no-such-source"})
	assert.Equal(t, codes.NotFound, status.Code(err))

	_, nobody := grpcNobody(t, s)
	_, err = f.query.ValidateQuery(nobody, &telescopev1.ValidateQueryRequest{Source: f.src})
	assert.Equal(t, codes.NotFound, status.Code(err), "without read the source is not there")

	viewer, viewerCtx := grpcNobody(t, s)
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, viewer.ID, rbac.RoleSourceViewer)
	resp, err = f.query.ValidateQuery(viewerCtx, &telescopev1.ValidateQueryRequest{Source: f.src, Query: "n > 1"})
	require.NoError(t, err, "read is enough: the columns are visible with it")
	assert.True(t, resp.GetValid())
}

func TestGRPCQuery_RefusesAQueryThatFailsTheCheck(t *testing.T) {
	f := newQueryFixture(t)
	start, end := fakeWindow()

	_, err := f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), Query: "data_source_fails and nope = 1"}},
	})
	diags := queryDiagnostics(t, err)
	require.Len(t, diags, 1, "refused before the source is read")
	assert.Equal(t, "query.query", diags[0].GetField())
	assert.Equal(t, "unknown_column", diags[0].GetCode())
	assert.Equal(t, int32(22), diags[0].GetRange().GetStart())
	assert.Contains(t, violations(t, err), "query.query")

	_, err = f.query.QueryLogs(f.adminCtx, &telescopev1.QueryLogsRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, nope")}},
	})
	diags = queryDiagnostics(t, err)
	require.Len(t, diags, 1)
	assert.Equal(t, "query.columns", diags[0].GetField())

	_, err = f.query.QueryHistogram(f.adminCtx, &telescopev1.QueryHistogramRequest{
		Source: f.src, Start: start, End: end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{Query: "nope = 1"}},
	})
	diags = queryDiagnostics(t, err)
	require.Len(t, diags, 1)
	assert.Equal(t, "query.query", diags[0].GetField())

	_, err = f.query.QueryColumnKeys(f.adminCtx, &telescopev1.QueryColumnKeysRequest{
		Source: f.src, Column: "body", Start: start, End: end, Query: "nope = 1",
	})
	diags = queryDiagnostics(t, err)
	require.Len(t, diags, 1)
	assert.Equal(t, "query", diags[0].GetField())
}

func TestGRPCSavedView_IsCheckedAgainstTheSource(t *testing.T) {
	s := requireStore(t)
	f := newQueryFixture(t)
	create := func(v *telescopev1.SavedView) error {
		v.Name = "checked"
		v.Scope = telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL
		_, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: v})
		return err
	}

	assert.Contains(t, violations(t, create(&telescopev1.SavedView{Query: "nope = 1"})), "saved_view.query")
	assert.Contains(t, violations(t, create(&telescopev1.SavedView{Columns: proto.String("n|nope")})), "saved_view.columns")
	assert.Contains(t, violations(t, create(&telescopev1.SavedView{GraphGroupColumn: proto.String("nope")})), "saved_view.graph_group_column")

	view, err := f.views.CreateSavedView(f.adminCtx, &telescopev1.CreateSavedViewRequest{Source: f.src, SavedView: &telescopev1.SavedView{
		Name: "numbers", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Columns: proto.String("n"), Query: "n > 1",
	}})
	require.NoError(t, err)

	testutil.SetSourceConfig(t, s, f.src, "t", `{"level": {"type": "String"}}`, `{}`)
	_, err = f.views.UpdateSavedView(f.adminCtx, &telescopev1.UpdateSavedViewRequest{
		Source:     f.src,
		SavedView:  &telescopev1.SavedView{Slug: view.GetSlug(), Name: "renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err, "a view the source no longer fits can still be renamed")

	_, err = f.views.UpdateSavedView(f.adminCtx, &telescopev1.UpdateSavedViewRequest{
		Source:     f.src,
		SavedView:  &telescopev1.SavedView{Slug: view.GetSlug(), Columns: proto.String("n, level")},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"columns"}},
	})
	assert.Contains(t, violations(t, err), "saved_view.columns", "a changed expression is checked")
}
