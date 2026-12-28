package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const (
	loadMoreKind      = "loadmorefake"
	loadMoreWholeKind = "loadmorewholefake"
	loadMoreColumns   = `{"n": {"type": "UInt64"}, "one_time": {"type": "bool"}, "time_runs_out": {"type": "bool"}, "wide": {"type": "bool"}}`
)

var loadMoreWideText = strings.Repeat("x", 5<<20)

var (
	loadMoreGroups = []int{1, 3, 1, 4, 2, 1, 3}
	loadMoreReads  sync.Map
)

type loadMoreFake struct {
	datasources.DataSource
}

type loadMoreWholeFake struct{ loadMoreFake }

func (loadMoreWholeFake) ReadsWholeWindow() bool { return true }

func loadMoreRows(query string) []datasources.Row {
	groups := loadMoreGroups
	if query == "one_time" {
		groups = []int{datasources.MaxPageSize + 5, 2}
	}
	var out []datasources.Row
	for g, size := range groups {
		for range size {
			out = append(out, datasources.Row{Time: fakeLogsBase.Add(-time.Duration(g) * time.Second), Values: []any{uint64(len(out) + 1)}})
		}
	}
	return out
}

func (loadMoreFake) FetchData(_ context.Context, src datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	reads, _ := loadMoreReads.LoadOrStore(src.Slug, &[]datasources.TimeRange{})
	*reads.(*[]datasources.TimeRange) = append(*reads.(*[]datasources.TimeRange), in.Range)

	res := datasources.ReadResult{Columns: []datasources.Column{{Name: "n", Type: "UInt64"}}}
	window := in.Range
	if stop := window.To.Add(-2 * time.Second); in.Query == "time_runs_out" && window.From.Before(stop) && stop.After(fakeLogsBase.Add(-7*time.Second)) {
		window.From, res.StoppedAt = stop, stop
	}
	budget := datasources.NewReadBudget(in.MaxBytes)
	for _, r := range loadMoreRows(in.Query) {
		if !window.Contains(r.Time) || len(res.Rows) >= in.Limit {
			continue
		}
		if in.Query == "wide" {
			r.Values = append(r.Values, loadMoreWideText)
		}
		if !budget.Take(r.Values) {
			res.Cut = true
			break
		}
		res.Rows = append(res.Rows, r)
	}
	if in.Query == "wide" {
		res.Columns = append(res.Columns, datasources.Column{Name: "text", Type: "String"})
	}
	return res, nil, nil
}

func (f loadMoreFake) FetchDataAndGraph(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	res, fe, err := f.FetchData(ctx, src, connData, in)
	counter := datasources.NewHistogramCounter(in, false)
	for _, r := range loadMoreRows(in.Query) {
		counter.Add(r.Time, nil)
	}
	return datasources.DataAndGraph{Read: res, Graph: counter.Histogram(datasources.StreamFailures{})}, fe, err
}

func init() {
	datasources.Register(loadMoreKind, loadMoreFake{})
	datasources.Register(loadMoreWholeKind, loadMoreWholeFake{})
}

type loadMoreFixture struct {
	limitsFixture
	srv    *httptest.Server
	client *http.Client
}

func newLoadMore(t *testing.T, kind string) loadMoreFixture {
	t.Helper()
	s := requireStore(t)
	connSlug := testutil.UniqueSlug(t, "lm")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, validClickhouseData)
	slug := testutil.UniqueSlug(t, "lms")
	srcID := testutil.CreateSource(t, s, kind, slug, &connID)
	testutil.SetSourceConfig(t, s, slug, "t", loadMoreColumns, `{}`)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	f := loadMoreFixture{
		limitsFixture: limitsFixture{s: s, connID: connID, connSlug: connSlug, sourceID: srcID, sourceSlug: slug},
		srv:           srv,
	}
	f.client, _ = f.user(t, rbac.RoleSourceUser)
	return f
}

func (f loadMoreFixture) user(t *testing.T, role string) (*http.Client, int64) {
	t.Helper()
	name := testutil.UniqueUsername(t)
	u := testutil.CreateLocalUser(t, f.s, name, "p@ssword12")
	if role != "" {
		testutil.GrantSourceRoleToUserFixture(t, f.s, f.sourceID, u.ID, role)
	}
	client := newCookieClient(t)
	loginAsUser(t, f.srv, client, name, "p@ssword12")
	return client, u.ID
}

func (f loadMoreFixture) reads() []datasources.TimeRange {
	reads, ok := loadMoreReads.Load(f.sourceSlug)
	if !ok {
		return nil
	}
	return *reads.(*[]datasources.TimeRange)
}

func (f loadMoreFixture) post(t *testing.T, client *http.Client, route string, body map[string]any) rbacResponseEnvelope {
	t.Helper()
	resp, err := postJSON(t, f.srv, client, "/ui/v1/sources/"+f.sourceSlug+"/"+route, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	return decodeEnvelope(t, readAndClose(t, resp))
}

type loadMorePage struct {
	Rows []struct {
		Time struct {
			Unixtime int64 `json:"unixtime"`
		} `json:"time"`
		Data struct {
			N int `json:"n"`
		} `json:"data"`
	} `json:"rows"`
	Message  *string `json:"message"`
	Warnings []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"warnings"`
	Stopped       string `json:"stopped"`
	NextPageToken string `json:"next_page_token"`
	Graph         *struct {
		Total int `json:"total"`
	} `json:"graph"`
}

func (f loadMoreFixture) page(t *testing.T, route string, body map[string]any) loadMorePage {
	t.Helper()
	env := f.post(t, f.client, route, body)
	require.True(t, env.Result, "%v", env.Errors)
	require.Empty(t, env.Validation.Fields)
	return decodeData[loadMorePage](t, env)
}

func loadMoreBody(query string, limit int) map[string]any {
	return map[string]any{
		"columns": "n", "query": query, "raw_query": "", "context_columns": map[string]any{}, "limit": limit,
		"from": fakeLogsBase.Add(-time.Hour).UnixMilli(), "to": fakeLogsBase.Add(time.Second).UnixMilli(),
	}
}

func nextBody(body map[string]any, token string, size int) map[string]any {
	out := maps.Clone(body)
	out["page_token"], out["page_size"] = token, size
	return out
}

func numbers(p loadMorePage) []int {
	out := make([]int, len(p.Rows))
	for i, r := range p.Rows {
		out[i] = r.Data.N
	}
	return out
}

func TestUIv1LoadMore_PagesWithoutLossOrDuplicates(t *testing.T) {
	for _, kind := range []string{loadMoreKind, loadMoreWholeKind} {
		for _, route := range []string{"data", "data-and-graph"} {
			t.Run(kind+"/"+route, func(t *testing.T) {
				f := newLoadMore(t, kind)
				body := loadMoreBody("", 3)
				first := f.page(t, route, body)
				assert.Equal(t, []int{1, 2, 3, 4}, numbers(first), "the rows of one time come whole")
				assert.Empty(t, first.Warnings)
				require.NotEmpty(t, first.NextPageToken)
				if route == "data-and-graph" {
					require.NotNil(t, first.Graph)
					assert.Equal(t, 15, first.Graph.Total, "the graph counts the whole range")
				}

				got := numbers(first)
				pageOf := map[int64]int{}
				token, pages := first.NextPageToken, 1
				for _, r := range first.Rows {
					pageOf[r.Time.Unixtime] = pages
				}
				for token != "" {
					pages++
					require.Less(t, pages, 20, "paging must end")
					next := f.page(t, "data/next", nextBody(body, token, 2))
					assert.Nil(t, next.Graph)
					for _, r := range next.Rows {
						if seen, ok := pageOf[r.Time.Unixtime]; ok {
							assert.Equal(t, pages, seen, "a time is split between pages")
						}
						pageOf[r.Time.Unixtime] = pages
					}
					got = append(got, numbers(next)...)
					token = next.NextPageToken
				}
				var want []int
				for n := 1; n <= 15; n++ {
					want = append(want, n)
				}
				assert.Equal(t, want, got)
				assert.Greater(t, pages, 2)
			})
		}
	}
}

func TestUIv1LoadMore_ReadsOnlyOlderThanTheShownRows(t *testing.T) {
	f := newLoadMore(t, loadMoreWholeKind)
	body := loadMoreBody("", 4)
	first := f.page(t, "data-and-graph", body)
	f.page(t, "data/next", nextBody(body, first.NextPageToken, 4))
	from := fakeLogsBase.Add(-time.Hour)
	assert.Equal(t, []datasources.TimeRange{
		{From: from, To: fakeLogsBase.Add(time.Second)},
		{From: from, To: fakeLogsBase.Add(-time.Second)},
	}, f.reads())
}

func TestUIv1LoadMore_NoTokenWhenEverythingIsShown(t *testing.T) {
	for _, route := range []string{"data", "data-and-graph"} {
		f := newLoadMore(t, loadMoreKind)
		page := f.page(t, route, loadMoreBody("", 100))
		assert.Len(t, page.Rows, 15)
		assert.Empty(t, page.NextPageToken)
		assert.NotNil(t, page.Warnings)
	}
}

func TestUIv1LoadMore_ATimeWithMoreRowsThanAPage(t *testing.T) {
	for _, kind := range []string{loadMoreKind, loadMoreWholeKind} {
		t.Run(kind, func(t *testing.T) {
			f := newLoadMore(t, kind)
			body := loadMoreBody("one_time", 10)
			first := f.page(t, "data-and-graph", body)
			assert.Len(t, first.Rows, datasources.MaxPageSize)
			require.Len(t, first.Warnings, 1)
			assert.Equal(t, "time_group_truncated", first.Warnings[0].Code)
			assert.NotEmpty(t, first.Warnings[0].Message)

			next := f.page(t, "data/next", nextBody(body, first.NextPageToken, 10))
			assert.Len(t, next.Rows, 2)
			assert.Empty(t, next.Warnings)
			assert.Empty(t, next.NextPageToken)
		})
	}
}

func TestUIv1LoadMore_AReadStoppedByTimeGoesOn(t *testing.T) {
	f := newLoadMore(t, loadMoreKind)
	body := loadMoreBody("time_runs_out", 100)
	page := f.page(t, "data", body)
	assert.Equal(t, []int{1, 2, 3, 4}, numbers(page))
	require.NotNil(t, page.Message)
	assert.Contains(t, *page.Message, "the time ran out")
	assert.Equal(t, "the time ran out", page.Stopped)
	require.NotEmpty(t, page.NextPageToken)

	got := numbers(page)
	for i := 0; page.NextPageToken != ""; i++ {
		require.Less(t, i, 20, "paging must end")
		page = f.page(t, "data/next", nextBody(body, page.NextPageToken, 100))
		got = append(got, numbers(page)...)
	}
	assert.Len(t, got, 15)
	assert.Equal(t, 15, got[14])
}

func TestUIv1LoadMore_ALoadTakesAsManyBytesAsExecute(t *testing.T) {
	f := newLoadMore(t, loadMoreKind)
	body := loadMoreBody("wide", 3)
	first := f.page(t, "data", body)
	assert.Equal(t, []int{1, 2, 3, 4}, numbers(first), "20 MB are under the limit")
	assert.Empty(t, first.Stopped)

	next := f.page(t, "data/next", nextBody(body, first.NextPageToken, 5))
	assert.Equal(t, []int{5, 6, 7, 8, 9}, numbers(next), "25 MB of a load are under the same limit")
	assert.Empty(t, next.Stopped)

	cut := f.page(t, "data/next", nextBody(body, first.NextPageToken, 11))
	assert.Equal(t, []int{5, 6, 7, 8, 9, 10, 11}, numbers(cut)[:7])
	assert.Less(t, len(cut.Rows), 11)
	assert.Equal(t, "the answer reached the size limit of 32 MB", cut.Stopped)
	assert.NotEmpty(t, cut.NextPageToken)
	execute := f.page(t, "data", loadMoreBody("wide", 11))
	assert.Equal(t, cut.Stopped, execute.Stopped)
}

func TestUIv1LoadMore_BadRequests(t *testing.T) {
	f := newLoadMore(t, loadMoreKind)
	body := loadMoreBody("", 3)
	token := f.page(t, "data", body).NextPageToken
	before := len(f.reads())

	changed := map[string]any{
		"query": "n > 1", "columns": "n as other", "raw_query": "1 = 1", "context_columns": map[string]any{"container": []string{"api"}},
	}
	for field, value := range changed {
		other := nextBody(body, token, 3)
		other[field] = value
		env := f.post(t, f.client, "data/next", other)
		assert.False(t, env.Validation.Result, field)
		assert.Equal(t, "the token belongs to a request with other parameters", env.Validation.Fields["page_token"], field)
	}

	for _, bad := range []string{"", "garbage"} {
		env := f.post(t, f.client, "data/next", nextBody(body, bad, 3))
		assert.Equal(t, "not a page token", env.Validation.Fields["page_token"])
	}

	for _, size := range []int{-1, datasources.MaxPageSize + 1} {
		env := f.post(t, f.client, "data/next", nextBody(body, token, size))
		assert.Equal(t, fmt.Sprintf("Ensure this value is between 1 and %d.", datasources.MaxPageSize), env.Validation.Fields["page_size"])
	}

	other := newLoadMore(t, loadMoreKind)
	env := other.post(t, other.client, "data/next", nextBody(body, token, 3))
	assert.NotEmpty(t, env.Validation.Fields["page_token"], "a token of another source")

	assert.Len(t, f.reads(), before, "a refused request reads nothing")
	assert.Empty(t, other.reads())
}

func TestUIv1LoadMore_Rights(t *testing.T) {
	f := newLoadMore(t, loadMoreKind)
	body := loadMoreBody("", 3)
	next := nextBody(body, f.page(t, "data", body).NextPageToken, 3)
	before := len(f.reads())

	nobody, _ := f.user(t, "")
	env := f.post(t, nobody, "data/next", next)
	assert.False(t, env.Result)
	assert.Equal(t, []string{"source not found or you have no permission to read it"}, env.Errors)

	viewer, _ := f.user(t, rbac.RoleSourceViewer)
	env = f.post(t, viewer, "data/next", next)
	assert.False(t, env.Result)
	assert.Equal(t, []string{"insufficient permissions"}, env.Errors)
	assert.Len(t, f.reads(), before)

	reader, _ := f.user(t, rbac.RoleSourceUser)
	env = f.post(t, reader, "data/next", next)
	assert.True(t, env.Result, "the token carries no rights: a user who can read goes on from it")
}

func TestUIv1LoadMore_CountsInGuardrails(t *testing.T) {
	f := newLoadMore(t, loadMoreKind)
	f.setLimits(t, nil, func(l *store.Guardrails) { l.RatePerUserRequests, l.RatePerUserPeriodMS = iptr(2), i64ptr(3600000) })
	body := loadMoreBody("", 3)
	first := f.page(t, "data", body)
	second := f.page(t, "data/next", nextBody(body, first.NextPageToken, 3))
	env := f.post(t, f.client, "data/next", nextBody(body, second.NextPageToken, 3))
	assert.False(t, env.Result)
	refusal := decodeData[struct {
		Limit struct {
			Counter string `json:"counter"`
		} `json:"limit"`
	}](t, env)
	assert.Equal(t, "rate_per_user", refusal.Limit.Counter)
}
