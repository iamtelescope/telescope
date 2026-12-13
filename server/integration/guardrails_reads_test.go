package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const limitFakeKind = "limitfake"

var limitHolds sync.Map

type limitFake struct {
	datasources.DataSource
}

func (limitFake) Local(op datasources.Operation) bool { return op == datasources.OperationScope }

func (limitFake) FetchData(ctx context.Context, _ datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	if in.Query == "wait" {
		<-ctx.Done()
		return datasources.ReadResult{}, nil, ctx.Err()
	}
	if ch, ok := limitHolds.Load(in.Query); ok {
		select {
		case <-ch.(chan struct{}):
		case <-ctx.Done():
			return datasources.ReadResult{}, nil, ctx.Err()
		}
	}
	return datasources.ReadResult{Columns: []datasources.Column{{Name: "n", Type: "UInt64"}}}, nil, nil
}

func (limitFake) Autocomplete(context.Context, datasources.SourceContext, json.RawMessage, json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
	return datasources.AutocompleteResult{Items: []string{"a"}}, nil, nil
}

func (limitFake) DiscoverJSONKeys(context.Context, datasources.SourceContext, json.RawMessage, json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	return datasources.JSONKeysResult{Keys: []datasources.JSONKeyEntry{}}, nil, nil
}

func (limitFake) GetAllContextColumnsData(context.Context, datasources.SourceContext, json.RawMessage) (map[string]any, error) {
	return map[string]any{}, nil
}

func init() {
	datasources.Register(limitFakeKind, limitFake{})
}

type limitedReads struct {
	limitsFixture
	srv    *httptest.Server
	client *http.Client
	query  telescopev1.QueryServiceClient
	rpcCtx context.Context
}

const limitFakeColumns = `{"n": {"type": "UInt64"}, "wait": {"type": "bool"}, "holdslot": {"type": "bool"}}`

func newLimitedReads(t *testing.T) limitedReads {
	t.Helper()
	s := requireStore(t)
	connSlug := testutil.UniqueSlug(t, "lr")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, validClickhouseData)
	sourceSlug := testutil.UniqueSlug(t, "lrs")
	sourceID := testutil.CreateSource(t, s, limitFakeKind, sourceSlug, &connID)
	testutil.SetSourceConfig(t, s, sourceSlug, "t", limitFakeColumns, `{}`)

	username := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, username, "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	g := testutil.NewGRPC(t, s)
	_, rpcCtx := grpcAdmin(t, s)
	return limitedReads{
		limitsFixture: limitsFixture{s: s, connID: connID, connSlug: connSlug, sourceID: sourceID, sourceSlug: sourceSlug},
		srv:           srv,
		client:        client,
		query:         telescopev1.NewQueryServiceClient(g.Conn),
		rpcCtx:        rpcCtx,
	}
}

func (r limitedReads) ui(t *testing.T, path string, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	resp, err := postJSON(t, r.srv, r.client, "/ui/v1/sources/"+r.sourceSlug+"/"+path, body)
	require.NoError(t, err)
	return decodeEnvelope(t, readAndClose(t, resp))
}

func (r limitedReads) uiData(t *testing.T, query, from string) rbacResponseEnvelope {
	t.Helper()
	return r.ui(t, "data", map[string]any{"columns": "n", "query": query, "from": from, "to": "now", "limit": 10})
}

func (r limitedReads) logs(query, start string) error {
	_, err := r.query.QueryLogs(r.rpcCtx, &telescopev1.QueryLogsRequest{
		Source: r.sourceSlug,
		Spec:   &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Query: query, Columns: proto.String("n")}},
		Start:  start,
		End:    "now",
	})
	return err
}

func TestLimitedReads_RateRejection(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000) })

	require.True(t, r.uiData(t, "", "now-30m").Result)
	env := r.uiData(t, "", "now-30m")
	assert.False(t, env.Result)
	require.Len(t, env.Errors, 1)
	assert.Regexp(t, `^Limit reached on source `+r.sourceSlug+`: 1 queries per 1h per user\. Retry in (1h|59m\d+s)\.$`, env.Errors[0])

	require.NoError(t, r.logs("", "now-30m"), "the gRPC caller is another user with a budget of its own")
	err := r.logs("", "now-30m")
	st := status.Convert(err)
	require.Equal(t, codes.ResourceExhausted, st.Code(), "%v", err)
	var quota *errdetails.QuotaFailure
	var retry *errdetails.RetryInfo
	for _, d := range st.Details() {
		switch v := d.(type) {
		case *errdetails.QuotaFailure:
			quota = v
		case *errdetails.RetryInfo:
			retry = v
		}
	}
	require.NotNil(t, quota)
	assert.Equal(t, "source/"+r.sourceSlug, quota.GetViolations()[0].GetSubject())
	assert.Equal(t, "rate_per_user = 1 per 1h", quota.GetViolations()[0].GetDescription())
	require.NotNil(t, retry)
	assert.Greater(t, retry.GetRetryDelay().AsDuration(), 59*time.Minute)
}

func TestLimitedReads_SlotIsHeldForTheWholeQuery(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.MaxConcurrentPerUser = iptr(1) })
	release := make(chan struct{})
	limitHolds.Store("holdslot", release)
	defer limitHolds.Delete("holdslot")

	done := make(chan error, 1)
	go func() { done <- r.logs("holdslot", "now-30m") }()
	require.Eventually(t, func() bool {
		return r.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, r.sourceID) == 1
	}, 5*time.Second, 20*time.Millisecond)

	err := r.logs("", "now-30m")
	assert.Equal(t, codes.ResourceExhausted, status.Code(err), "%v", err)

	close(release)
	require.NoError(t, <-done)
	assert.Equal(t, 0, r.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, r.sourceID))
	assert.NoError(t, r.logs("", "now-30m"), "the slot is free again")
}

func TestLimitedReads_TimeoutNamesTheLimit(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.TimeoutMS = 1000 })
	want := "The query ran out of time: the timeout is 1s on source " + r.sourceSlug + "."

	started := time.Now()
	env := r.uiData(t, "wait", "now-30m")
	assert.Less(t, time.Since(started), 5*time.Second)
	assert.False(t, env.Result)
	assert.Equal(t, []string{want}, env.Errors)

	err := r.logs("wait", "now-30m")
	assert.Equal(t, codes.DeadlineExceeded, status.Code(err))
	assert.Equal(t, want, status.Convert(err).Message())
	assert.Equal(t, 0, r.count(t, `SELECT count(*) FROM guardrail_leases WHERE source_id = $1`, r.sourceID))
}

func TestLimitedReads_WindowOverTheLimitSpendsNothing(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) {
		l.MaxTimeRangeMS = i64ptr(3600000)
		l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000)
	})
	want := "The time range is longer than the 1h allowed on source " + r.sourceSlug + "."

	env := r.uiData(t, "", "now-2h")
	assert.False(t, env.Validation.Result)
	assert.Equal(t, want, env.Validation.Columns["from"])

	env = r.ui(t, "autocomplete", map[string]any{"column": "n", "value": "", "from": "now-2h", "to": "now"})
	assert.Equal(t, want, env.Validation.Columns["from"], "autocomplete scans the window too")

	err := r.logs("", "now-2h")
	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code(), "%v", err)
	var fields []string
	for _, d := range st.Details() {
		if br, ok := d.(*errdetails.BadRequest); ok {
			for _, v := range br.GetFieldViolations() {
				fields = append(fields, v.GetField())
			}
		}
	}
	assert.Equal(t, []string{"start"}, fields)

	assert.True(t, r.uiData(t, "", "now-30m").Result, "a refused window must not spend the rate")
}

func TestLimitedReads_LocalOperationsAreNotCounted(t *testing.T) {
	r := newLimitedReads(t)
	r.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(1), i64ptr(3600000) })

	for range 2 {
		resp, err := r.client.Get(r.srv.URL + "/ui/v1/sources/" + r.sourceSlug + "/context-columns-data")
		require.NoError(t, err)
		assert.True(t, decodeEnvelope(t, readAndClose(t, resp)).Result, "a local operation takes no slot and no rate")
	}
	assert.Equal(t, 0, r.count(t, `SELECT count(*) FROM guardrail_rate_state WHERE source_id = $1`, r.sourceID))

	keys := map[string]any{"column": "n", "segments": []string{"a"}, "from": "now-1h", "to": "now"}
	assert.True(t, r.ui(t, "json-keys", keys).Result)
	env := r.ui(t, "json-keys", keys)
	assert.False(t, env.Result, "json keys go to the source and are counted")
}
