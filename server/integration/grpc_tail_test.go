package integration

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const (
	tailFakeKind  = "tailfake"
	tailPanicBody = "panic"
)

type tailFake struct {
	datasources.DataSource
	mu   sync.Mutex
	rows map[string][]datasources.Row
}

var tailRows = &tailFake{rows: map[string][]datasources.Row{}}

func init() {
	datasources.Register(tailFakeKind, tailRows)
}

func (f *tailFake) add(key string, at time.Time, n uint64) {
	f.addBody(key, at, n, "{}")
}

func (f *tailFake) addBody(key string, at time.Time, n uint64, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.rows[key] = append(f.rows[key], datasources.Row{Time: at, Values: []any{n, "info", body}})
}

func (f *tailFake) FetchData(_ context.Context, src datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	f.mu.Lock()
	var out []datasources.Row
	for _, r := range f.rows[src.Slug] {
		if in.Range.Contains(r.Time) {
			if r.Values[2] == tailPanicBody {
				f.mu.Unlock()
				panic("the driver cannot read this row")
			}
			out = append(out, r)
		}
	}
	f.mu.Unlock()
	sort.SliceStable(out, func(i, j int) bool {
		if in.OldestFirst {
			return out[i].Time.Before(out[j].Time)
		}
		return out[i].Time.After(out[j].Time)
	})
	if in.Limit > 0 && len(out) > in.Limit {
		out = out[:in.Limit]
	}
	return datasources.ReadResult{
		Windows: []datasources.ReadWindow{{Range: in.Range, Rows: len(out)}},
		Columns: []datasources.Column{
			{Name: "n", Type: "UInt64"},
			{Name: "level", Type: "LowCardinality(String)"},
			{Name: "body", Type: "String", JSONString: true},
		},
		Rows: out,
	}, nil, nil
}

type tailFixture struct {
	queryFixture
	userID int64
	addr   string
}

func newTailFixture(t *testing.T) tailFixture {
	t.Helper()
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	connID := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	src := testutil.UniqueSlug(t, "tail")
	srcID := testutil.CreateSource(t, s, tailFakeKind, src, &connID)
	testutil.SetSourceConfig(t, s, src, "t", fakeLogsColumns, `{}`)
	u, ctx := grpcAdmin(t, s)
	return tailFixture{
		queryFixture: queryFixture{
			src:      src,
			srcID:    srcID,
			query:    telescopev1.NewQueryServiceClient(g.Conn),
			views:    telescopev1.NewSavedViewServiceClient(g.Conn),
			adminCtx: ctx,
		},
		userID: u.ID,
		addr:   g.Server.Addr(),
	}
}

func (f tailFixture) request() *telescopev1.TailLogsRequest {
	return &telescopev1.TailLogsRequest{
		Source: f.src,
		Spec:   &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n")}},
	}
}

type tailReader struct {
	t       *testing.T
	stream  grpc.ServerStreamingClient[telescopev1.TailLogsResponse]
	cancel  context.CancelFunc
	columns []*telescopev1.LogColumn
	ns      []uint64
	gaps    []*telescopev1.TailGap
	beats   int
	token   string
	err     error
}

func openTail(t *testing.T, ctx context.Context, c telescopev1.QueryServiceClient, req *telescopev1.TailLogsRequest) *tailReader {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	t.Cleanup(cancel)
	stream, err := c.TailLogs(ctx, req)
	require.NoError(t, err)
	return &tailReader{t: t, stream: stream, cancel: cancel}
}

func (r *tailReader) next() bool {
	msg, err := r.stream.Recv()
	if err != nil {
		r.err = err
		return false
	}
	r.token = msg.GetResumeToken()
	switch ev := msg.GetEvent().(type) {
	case *telescopev1.TailLogsResponse_Rows:
		if len(ev.Rows.GetColumns()) > 0 {
			require.Nil(r.t, r.columns, "columns come once")
			r.columns = ev.Rows.GetColumns()
		}
		for _, row := range ev.Rows.GetRows() {
			r.ns = append(r.ns, row.GetValues()[0].GetUintValue())
		}
	case *telescopev1.TailLogsResponse_Gap:
		r.gaps = append(r.gaps, ev.Gap)
	case *telescopev1.TailLogsResponse_Heartbeat:
		r.beats++
	}
	return true
}

func (r *tailReader) until(cond func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		require.True(r.t, time.Now().Before(deadline), "the stream did not reach the state in time; rows %v", r.ns)
		require.True(r.t, r.next(), "the stream ended: %v", r.err)
	}
}

func seq(from, to uint64) []uint64 {
	var out []uint64
	for n := from; n <= to; n++ {
		out = append(out, n)
	}
	return out
}

func TestGRPCTailLogs_SendsOldRowsThenNewOnesOnce(t *testing.T) {
	f := newTailFixture(t)
	now := time.Now().UTC()
	tailRows.add(f.src, now.Add(-2*time.Hour), 1)
	tailRows.add(f.src, now.Add(-30*time.Minute), 2)
	tailRows.add(f.src, now.Add(-30*time.Minute), 3)
	tailRows.add(f.src, now.Add(-time.Minute), 4)

	req := f.request()
	req.Start = "now-1h"
	r := openTail(t, f.adminCtx, f.query, req)
	r.until(func() bool { return len(r.ns) >= 3 })
	assert.Equal(t, []uint64{2, 3, 4}, r.ns)
	require.Len(t, r.columns, 1)
	assert.Equal(t, "n", r.columns[0].GetName())

	tailRows.add(f.src, time.Now().UTC(), 5)
	tailRows.add(f.src, time.Now().UTC(), 6)
	r.until(func() bool { return len(r.ns) >= 5 })
	r.until(func() bool { return r.beats > 0 })
	assert.Equal(t, seq(2, 6), r.ns)
	assert.NotEmpty(t, r.token)
}

func TestGRPCTailLogs_SendsALateRowOnce(t *testing.T) {
	f := newTailFixture(t)
	r := openTail(t, f.adminCtx, f.query, func() *telescopev1.TailLogsRequest {
		req := f.request()
		req.Start = "now-5m"
		return req
	}())
	newest := time.Now().UTC().Add(-time.Second)
	tailRows.add(f.src, newest, 1)
	r.until(func() bool { return len(r.ns) >= 1 })

	tailRows.add(f.src, newest.Add(-100*time.Millisecond), 2)
	tailRows.add(f.src, newest.Add(-9*time.Second), 3)
	tailRows.add(f.src, newest.Add(-time.Minute), 4)
	r.until(func() bool { return len(r.ns) >= 3 })
	beats := r.beats
	r.until(func() bool { return r.beats >= beats+2 })
	assert.Equal(t, []uint64{1, 3, 2}, r.ns, "late rows come once, a row later than the lookback does not")
}

func TestGRPCTailLogs_ManyRowsOfOneTimeDoNotHoldTheStream(t *testing.T) {
	f := newTailFixture(t)
	at := time.Now().UTC().Add(-time.Minute)
	const total = 12000
	for n := uint64(1); n <= total; n++ {
		tailRows.add(f.src, at, n)
	}
	req := f.request()
	req.Start = "now-5m"
	r := openTail(t, f.adminCtx, f.query, req)
	r.until(func() bool { return len(r.gaps) > 0 })
	assert.Equal(t, telescopev1.TailGapReason_TAIL_GAP_REASON_BACKLOG, r.gaps[0].GetReason())
	sent := len(r.ns)
	tailRows.add(f.src, time.Now().UTC().Add(100*time.Millisecond), total+1)
	r.until(func() bool { return len(r.ns) > sent })
	assert.Equal(t, uint64(total+1), r.ns[len(r.ns)-1])
}

func TestGRPCTailLogs_ResumesFromTheToken(t *testing.T) {
	f := newTailFixture(t)
	at := time.Now().UTC().Add(-time.Minute)
	for n := uint64(1); n <= 3; n++ {
		tailRows.add(f.src, at, n)
	}
	req := f.request()
	req.Start = "now-5m"
	r := openTail(t, f.adminCtx, f.query, req)
	r.until(func() bool { return len(r.ns) >= 3 })
	r.cancel()

	tailRows.add(f.src, at, 4)
	tailRows.add(f.src, time.Now().UTC(), 5)
	req.ResumeToken = r.token
	req.Start = ""
	again := openTail(t, f.adminCtx, f.query, req)
	again.until(func() bool { return len(again.ns) >= 2 })
	assert.Equal(t, []uint64{4, 5}, again.ns)
	require.Len(t, again.columns, 1, "a resumed stream sends the columns again")

	other := f.request()
	other.Spec = &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n, level")}}
	other.ResumeToken = r.token
	bad := openTail(t, f.adminCtx, f.query, other)
	require.False(t, bad.next())
	assert.Equal(t, codes.InvalidArgument, status.Code(bad.err))
	assert.Equal(t, "resume_token", violationField(t, bad.err))
}

func TestGRPCTailLogs_RefusesWhatItCannotFollow(t *testing.T) {
	f := newTailFixture(t)
	cases := map[string]struct {
		field  string
		change func(*telescopev1.TailLogsRequest)
	}{
		"raw query": {"query.raw_query", func(r *telescopev1.TailLogsRequest) {
			r.Spec = &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("n"), RawQuery: "n > 1"}}
		}},
		"future start": {"start", func(r *telescopev1.TailLogsRequest) { r.Start = time.Now().Add(time.Hour).Format(time.RFC3339) }},
		"bad start":    {"start", func(r *telescopev1.TailLogsRequest) { r.Start = "yesterday" }},
		"bad token":    {"resume_token", func(r *telescopev1.TailLogsRequest) { r.ResumeToken = "nope" }},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			req := f.request()
			c.change(req)
			r := openTail(t, f.adminCtx, f.query, req)
			require.False(t, r.next())
			assert.Equal(t, codes.InvalidArgument, status.Code(r.err), r.err)
			assert.Equal(t, c.field, violationField(t, r.err))
		})
	}
}

func TestGRPCTailLogs_EndsWhenTheOwnerIsDisabled(t *testing.T) {
	f := newTailFixture(t)
	s := requireStore(t)
	r := openTail(t, f.adminCtx, f.query, f.request())
	r.until(func() bool { return r.columns != nil })
	require.NoError(t, s.SetUserActive(context.Background(), f.userID, false))
	for r.next() {
	}
	assert.Equal(t, codes.Unauthenticated, status.Code(r.err), r.err)
}

func TestGRPCTailLogs_PerUserLimitAndRelease(t *testing.T) {
	f := newTailFixture(t)
	var open []*tailReader
	for range 3 {
		r := openTail(t, f.adminCtx, f.query, f.request())
		r.until(func() bool { return r.columns != nil })
		open = append(open, r)
	}
	extra := openTail(t, f.adminCtx, f.query, f.request())
	require.False(t, extra.next())
	assert.Equal(t, codes.ResourceExhausted, status.Code(extra.err), extra.err)

	open[0].cancel()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r := openTail(t, f.adminCtx, f.query, f.request())
		if r.next() {
			break
		}
		require.Equal(t, codes.ResourceExhausted, status.Code(r.err), r.err)
		require.True(t, time.Now().Before(deadline), "the lease of a closed stream was not released")
		time.Sleep(50 * time.Millisecond)
	}
}

func TestGRPCTailLogs_BytesLimitSendsAGap(t *testing.T) {
	f := newTailFixture(t)
	s := requireStore(t)
	row, err := s.GetGuardrails(context.Background(), store.GuardrailsOwner{SourceID: f.srcID})
	require.NoError(t, err)
	row.MaxStreamBytesPerMin = iptr(1024)
	_, err = s.UpdateGuardrails(context.Background(), row)
	require.NoError(t, err)

	at := time.Now().UTC().Add(-time.Minute)
	for n := uint64(1); n <= 200; n++ {
		tailRows.add(f.src, at.Add(time.Duration(n)*time.Millisecond), n)
	}
	req := f.request()
	req.Start = "now-5m"
	r := openTail(t, f.adminCtx, f.query, req)
	r.until(func() bool { return len(r.gaps) > 0 })
	gap := r.gaps[0]
	assert.Equal(t, telescopev1.TailGapReason_TAIL_GAP_REASON_BYTES_LIMIT, gap.GetReason())
	assert.Positive(t, gap.GetDroppedRows())
	assert.Less(t, len(r.ns), 200)
	assert.Equal(t, 200, len(r.ns)+int(gap.GetDroppedRows()), "every row is sent or counted in the gap")
	assert.Contains(t, gap.GetMessage(), "max_stream_bytes_per_minute")
}

func violationField(t *testing.T, err error) string {
	t.Helper()
	for _, d := range status.Convert(err).Details() {
		if br, ok := d.(*errdetails.BadRequest); ok && len(br.GetFieldViolations()) > 0 {
			return br.GetFieldViolations()[0].GetField()
		}
	}
	return ""
}

func TestGRPCTailLogs_EndsWhenACustomRoleLosesUse(t *testing.T) {
	f := newTailFixture(t)
	s := requireStore(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "reader")
	role, err := s.CreateRole(ctx, store.CreateRoleParams{
		Kind: rbac.RoleKindSource, Slug: slug, Name: slug,
		Permissions: []string{rbac.PermSourceRead, rbac.PermSourceUse},
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteRole(context.Background(), role.ID) })
	reader := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	testutil.GrantSourceRoleToUserFixture(t, s, f.srcID, reader.ID, role.Slug)
	readerCtx := testutil.WithBearer(ctx, issueToken(t, s, reader.ID, store.APITokenModeFull, nil))

	req := f.request()
	req.Start = "now-1h"
	tailRows.add(f.src, time.Now().UTC().Add(-time.Minute), 1)
	r := openTail(t, readerCtx, f.query, req)
	r.until(func() bool { return len(r.ns) >= 1 })

	_, err = s.UpdateRole(ctx, store.UpdateRoleParams{ID: role.ID, Name: role.Name, Permissions: []string{rbac.PermSourceRead}})
	require.NoError(t, err)
	time.Sleep(time.Second)
	tailRows.add(f.src, time.Now().UTC(), 2)
	time.AfterFunc(5*time.Second, r.cancel)
	for r.next() {
	}
	require.Error(t, r.err)
	assert.NotEqual(t, codes.Canceled, status.Code(r.err), "the server ends the stream: %v", r.err)
	assert.Equal(t, []uint64{1}, r.ns, "no row after the role lost use")
}

func TestGRPCTailLogs_EndsWhenTheSourceChanges(t *testing.T) {
	f := newTailFixture(t)
	s := requireStore(t)
	req := f.request()
	req.Start = "now-1h"
	tailRows.add(f.src, time.Now().UTC().Add(-time.Minute), 1)
	r := openTail(t, f.adminCtx, f.query, req)
	r.until(func() bool { return len(r.ns) >= 1 })

	testutil.SetSourceConfig(t, s, f.src, "t", fakeLogsColumns, `{"table": "replacement"}`)
	time.Sleep(time.Second)
	tailRows.add(f.src, time.Now().UTC(), 2)
	time.AfterFunc(5*time.Second, r.cancel)
	for r.next() {
	}
	assert.Equal(t, codes.Unavailable, status.Code(r.err), "the stream ends, to be opened again on the new target: %v", r.err)
	assert.Equal(t, []uint64{1}, r.ns, "no row of the old target after the change")
}

func TestGRPCTailLogs_EndsWhileTheClientDoesNotRead(t *testing.T) {
	f := newTailFixture(t)
	s := requireStore(t)
	conn, err := grpc.NewClient(f.addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithInitialWindowSize(1<<16),
		grpc.WithInitialConnWindowSize(1<<16),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	req := f.request()
	req.GetQuery().Columns = proto.String("n, body")
	r := openTail(t, f.adminCtx, telescopev1.NewQueryServiceClient(conn), req)
	r.until(func() bool { return r.beats > 0 })
	body := `{"pad":"` + strings.Repeat("x", 4096) + `"}`
	at := time.Now().UTC()
	for n := uint64(1); n <= 400; n++ {
		tailRows.addBody(f.src, at.Add(time.Duration(n)*time.Millisecond), n, body)
	}

	leases := func() int {
		var n int
		require.NoError(t, s.(*pgstore.Store).Pool().QueryRow(context.Background(),
			`SELECT count(*) FROM guardrail_leases WHERE source_id = $1 AND operation = 'tail'`, f.srcID).Scan(&n))
		return n
	}
	time.Sleep(time.Second)
	require.Equal(t, 1, leases(), "the stream is open and its client reads nothing")

	require.NoError(t, s.SetUserActive(context.Background(), f.userID, false))
	deadline := time.Now().Add(5 * time.Second)
	for leases() > 0 {
		require.True(t, time.Now().Before(deadline), "a send that waits on the client must not keep a stream of a disabled user open")
		time.Sleep(50 * time.Millisecond)
	}
	for r.next() {
	}
	assert.Equal(t, codes.Unauthenticated, status.Code(r.err), r.err)
}

func tailHandled(t *testing.T, code string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	var n float64
	for _, f := range families {
		if f.GetName() != "grpc_server_handled_total" {
			continue
		}
		for _, m := range f.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["grpc_method"] == "TailLogs" && labels["grpc_code"] == code {
				n += m.GetCounter().GetValue()
			}
		}
	}
	return n
}

func TestGRPCTailLogs_AClientThatStopsIsCanceledNotUnknown(t *testing.T) {
	f := newTailFixture(t)
	canceled, unknown := tailHandled(t, "Canceled"), tailHandled(t, "Unknown")
	r := openTail(t, f.adminCtx, f.query, f.request())
	r.until(func() bool { return r.beats > 0 })
	r.cancel()
	deadline := time.Now().Add(5 * time.Second)
	for tailHandled(t, "Canceled") == canceled {
		require.True(t, time.Now().Before(deadline), "the server did not count the stream as canceled")
		time.Sleep(20 * time.Millisecond)
	}
	assert.Equal(t, unknown, tailHandled(t, "Unknown"))
}

func TestGRPCTailLogs_APanicOfASourceEndsOnlyTheStream(t *testing.T) {
	f := newTailFixture(t)
	tailRows.addBody(f.src, time.Now().UTC().Add(-time.Minute), 1, tailPanicBody)
	req := f.request()
	req.Start = "now-1h"
	r := openTail(t, f.adminCtx, f.query, req)
	for r.next() {
	}
	require.Error(t, r.err)
	assert.NotContains(t, r.err.Error(), "the driver cannot read this row")

	req.Start = "now"
	again := openTail(t, f.adminCtx, f.query, req)
	tailRows.add(f.src, time.Now().UTC().Add(100*time.Millisecond), 2)
	again.until(func() bool { return len(again.ns) == 1 })
	assert.Equal(t, []uint64{2}, again.ns)
}
