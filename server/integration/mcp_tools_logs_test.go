package integration

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type mcpLogs struct {
	Source    string `json:"source"`
	TimeRange struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"time_range"`
	ServerTime     string   `json:"server_time"`
	Columns        []string `json:"columns"`
	Rows           [][]any  `json:"rows"`
	Returned       int      `json:"returned"`
	HasMore        bool     `json:"has_more"`
	NextCursor     string   `json:"next_cursor"`
	LimitedBy      string   `json:"limited_by"`
	TruncatedCells int      `json:"truncated_cells"`
	EmptyReason    string   `json:"empty_reason"`
	Notes          []string `json:"notes"`
	Link           string   `json:"link"`
}

func (f *mcpToolsFixture) logSource(t *testing.T) (string, int64) {
	t.Helper()
	connID := testutil.CreateConnection(t, f.s, "clickhouse", testutil.UniqueGroupName(t), validClickhouseData)
	slug := testutil.UniqueSlug(t, "logs")
	id := testutil.CreateSource(t, f.s, fakeLogsKind, slug, &connID)
	testutil.SetSourceConfig(t, f.s, slug, "t", fakeLogsColumns, `{}`)
	return slug, id
}

func logArgs(source string, extra map[string]any) map[string]any {
	start, end := fakeWindow()
	out := map[string]any{"source": source, "columns": "n, level", "start": start, "end": end}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func TestMCPLogs_PagesByRowsWithoutLossOrDuplicates(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)
	args := logArgs(source, map[string]any{"limit": 4})

	var seen []any
	pages := 0
	for {
		page := mcpJSON[mcpLogs](t, session, "query_logs", args)
		pages++
		require.Equal(t, []string{"n", "level"}, page.Columns, "the names of the columns are in the answer once")
		require.Equal(t, len(page.Rows), page.Returned)
		for _, row := range page.Rows {
			require.Len(t, row, 2)
			seen = append(seen, row[0])
		}
		if pages == 1 {
			assert.Equal(t, "18446744073709551615", page.Rows[0][0], "an integer above 2^53 is a string")
			assert.EqualValues(t, 2, page.Rows[1][0])
			start, end := fakeWindow()
			assert.Equal(t, start, page.TimeRange.Start)
			assert.Equal(t, end, page.TimeRange.End)
			at, err := time.Parse(time.RFC3339, page.ServerTime)
			require.NoError(t, err)
			assert.WithinDuration(t, time.Now(), at, time.Minute)
			assert.Equal(t, "limit", page.LimitedBy)
			link, err := url.Parse(page.Link)
			require.NoError(t, err)
			assert.Equal(t, "/explore/logs/"+source, link.Path)
			assert.Equal(t, "n, level", link.Query().Get("columns"))
			assert.NotEmpty(t, link.Query().Get("from"))
		}
		if !page.HasMore {
			assert.Empty(t, page.NextCursor)
			break
		}
		require.NotEmpty(t, page.NextCursor)
		args["cursor"] = page.NextCursor
		require.Less(t, pages, 20)
	}
	assert.Len(t, seen, 15, "every row is read once")
	unique := map[any]bool{}
	for _, n := range seen {
		unique[n] = true
	}
	assert.Len(t, unique, 15)
	assert.Greater(t, pages, 2)
}

func TestMCPLogs_TheByteBudgetStopsTheAnswerAndTheCursorGoesOn(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)
	args := logArgs(source, map[string]any{"query": "colliding_keys", "columns": "n, level", "max_bytes": 2048, "limit": 100})

	var seen []float64
	for pages := 0; pages < 3; pages++ {
		text, isError := mcpCall(t, session, "query_logs", args)
		require.False(t, isError, text)
		var page mcpLogs
		require.NoError(t, json.Unmarshal([]byte(text), &page))
		require.Equal(t, "max_bytes", page.LimitedBy)
		require.True(t, page.HasMore)
		require.NotEmpty(t, page.Rows)
		require.Less(t, page.Returned, 100)
		rows := text[strings.Index(text, `"rows":`):strings.Index(text, `"returned":`)]
		assert.LessOrEqual(t, len(rows), 2048+32, "the rows fit the budget")
		for _, row := range page.Rows {
			seen = append(seen, row[0].(float64))
		}
		args["cursor"] = page.NextCursor
	}
	for i, n := range seen {
		assert.EqualValues(t, i, n, "the cursor goes on from the row after the last one")
	}
}

func TestMCPLogs_ALongValueIsCutAndATimeGroupThatDoesNotFitSaysSo(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)

	page := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, map[string]any{"query": "huge_at_start", "columns": "n, body", "max_bytes": 4096}))
	require.NotEmpty(t, page.Rows)
	assert.Less(t, page.Returned, 4, "four rows of one time do not fit")
	assert.Equal(t, "max_bytes", page.LimitedBy)
	assert.Equal(t, page.Returned, page.TruncatedCells)
	body := page.Rows[0][1].(string)
	assert.Less(t, len(body), 2100)
	assert.Contains(t, body, "[cut: 2000 of 1000000 characters shown]")
	notes := strings.Join(page.Notes, " ")
	assert.Contains(t, notes, "More rows have the time")
	assert.Contains(t, notes, "the cursor does not return them")
	assert.Contains(t, notes, "were cut")
	assert.True(t, page.HasMore, "the cursor goes on with the rows before this time")

	most := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, map[string]any{"query": "colliding_keys", "columns": "n, level", "max_bytes": 128 << 10, "limit": 500}))
	assert.NotEmpty(t, most.Rows, "the largest budget of rows is not stopped by the limit on other answers")
}

func TestMCPLogs_AnEmptyAnswerSaysWhy(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)
	far := map[string]any{"start": "2020-01-01T00:00:00Z", "end": "2020-01-02T00:00:00Z"}
	with := func(a, b map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range a {
			out[k] = v
		}
		for k, v := range b {
			out[k] = v
		}
		return out
	}

	noData := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, far))
	assert.Empty(t, noData.Rows)
	assert.Equal(t, "no_data_in_time_range", noData.EmptyReason)
	assert.False(t, noData.HasMore)

	alsoNoData := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, with(far, map[string]any{"query": "matches_nothing"})))
	assert.Equal(t, "no_data_in_time_range", alsoNoData.EmptyReason, "the check with no query found nothing too")

	filtered := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, map[string]any{"query": "matches_nothing"}))
	assert.Empty(t, filtered.Rows)
	assert.Equal(t, "the_query_matched_nothing", filtered.EmptyReason)
	assert.Contains(t, strings.Join(filtered.Notes, " "), "count_logs")

	unknown := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, with(far, map[string]any{"query": "streams_failed"})))
	assert.Equal(t, "unknown", unknown.EmptyReason, "a part of the source did not answer")

	full := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, nil))
	assert.Empty(t, full.EmptyReason)
	assert.Len(t, full.Rows, 15)
	assert.Empty(t, full.LimitedBy)
}

func TestMCPLogs_ArgumentsAndLimitsOfTheSource(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)

	first := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, map[string]any{"limit": 4}))
	require.NotEmpty(t, first.NextCursor)
	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"no columns":            {map[string]any{"source": source}, "Give the argument columns"},
		"a view and columns":    {logArgs(source, map[string]any{"saved_view": "v"}), "not the two"},
		"a view and a context":  {map[string]any{"source": source, "saved_view": "v", "context_columns": map[string]any{"pod": "a"}}, "its own context columns"},
		"too many rows":         {logArgs(source, map[string]any{"limit": 100000}), "at most 500 on this source"},
		"too few bytes":         {logArgs(source, map[string]any{"max_bytes": 10}), "at least 1024"},
		"too many bytes":        {logArgs(source, map[string]any{"max_bytes": 100 << 20}), "at most"},
		"not a cursor":          {logArgs(source, map[string]any{"cursor": "nonsense"}), "is not a cursor"},
		"a cursor of others":    {logArgs(source, map[string]any{"limit": 4, "columns": "n", "cursor": first.NextCursor}), "other arguments"},
		"an unknown column":     {logArgs(source, map[string]any{"columns": "no_such_column"}), "columns"},
		"a bad time":            {logArgs(source, map[string]any{"start": "yesterday"}), "start"},
		"an unknown context":    {logArgs(source, map[string]any{"context_columns": map[string]any{"pod": "a"}}), "This source has no context columns; unknown: pod"},
		"a source out of reach": {logArgs("no-such-source", nil), "There is no source"},
		"the data source fails": {logArgs(source, map[string]any{"query": "data_source_fails"}), "Memory limit exceeded"},
	} {
		text, isError := mcpCall(t, session, "query_logs", tc.args)
		assert.True(t, isError, name)
		assert.Contains(t, text, tc.want, name)
		assert.NotContains(t, text, "internal error", name)
	}

	onlyStart := map[string]any{"source": source, "columns": "n", "start": "yesterday"}
	text, isError := mcpCall(t, session, "query_logs", onlyStart)
	assert.True(t, isError)
	assert.NotContains(t, text, "end:", "an end that was not given and has a default is not named")
	text, isError = mcpCall(t, session, "count_logs", map[string]any{"source": source, "start": "now", "end": "now-1h"})
	assert.True(t, isError)
	assert.Contains(t, text, "The start must be before the end")
	assert.NotContains(t, text, "may not be blank")

	three := 3
	_, fieldErrs, err := f.deps.Guardrails.Update(context.Background(), f.admin, guardrails.Resource{Kind: guardrails.ResourceSource, Name: source},
		guardrails.Limits{MCPLogsMaxRows: &three}, []string{guardrails.FieldMCPLogsMaxRows})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	capped, isError := mcpCall(t, session, "query_logs", logArgs(source, map[string]any{"limit": 4}))
	assert.True(t, isError)
	assert.Contains(t, capped, "at most 3 on this source")
	byDefault := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, nil))
	assert.LessOrEqual(t, byDefault.Returned, 4, "the default follows the limit of the source; a group of one time is kept whole")
	assert.True(t, byDefault.HasMore)
}

func TestMCPLogs_TheRawQueryArgumentIsShownOnlyWithThePermission(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, sourceID := f.logSource(t)
	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceUser)
	schema := func(session *mcp.ClientSession) string {
		res, err := session.ListTools(context.Background(), nil)
		require.NoError(t, err)
		for _, tool := range res.Tools {
			if tool.Name == "query_logs" {
				raw, err := json.Marshal(tool.InputSchema)
				require.NoError(t, err)
				return string(raw)
			}
		}
		t.Fatal("query_logs is not in the list")
		return ""
	}
	user := f.session(t, f.key(t))
	assert.NotContains(t, schema(user), "raw_query")
	assert.Contains(t, schema(user), "saved_view")
	assert.Contains(t, schema(f.adminSession(t)), "raw_query")
	listed, err := user.ListTools(context.Background(), nil)
	require.NoError(t, err)
	for _, tool := range listed.Tools {
		if tool.Name == "count_logs" {
			raw, err := json.Marshal(tool.InputSchema)
			require.NoError(t, err)
			assert.NotContains(t, string(raw), "raw_query")
			assert.Contains(t, string(raw), "group_by")
		}
	}

	refused, isError := mcpCall(t, user, "query_logs", logArgs(source, map[string]any{"raw_query": "1 = 1"}))
	assert.True(t, isError, "the hidden argument does not work for a caller without the permission")
	assert.NotContains(t, refused, "internal error")

	rows := mcpJSON[mcpLogs](t, user, "query_logs", logArgs(source, nil))
	assert.Len(t, rows.Rows, 15, "a user of the source reads the logs")
}

func TestMCPLogs_ACursorOfASavedViewStopsWhenTheViewChanges(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)
	start, end := fakeWindow()
	made := mcpJSON[map[string]any](t, session, "create_saved_view", map[string]any{
		"source": source, "name": "All", "columns": "n, level", "from": start, "to": end,
	})
	view := made["slug"].(string)
	args := map[string]any{"source": source, "saved_view": view, "limit": 4}

	first := mcpJSON[mcpLogs](t, session, "query_logs", args)
	require.Equal(t, []string{"n", "level"}, first.Columns)
	require.True(t, first.HasMore)
	assert.Equal(t, start, first.TimeRange.Start, "the time range of the view is used")
	assert.Contains(t, first.Link, "view="+view)

	args["cursor"] = first.NextCursor
	second := mcpJSON[mcpLogs](t, session, "query_logs", args)
	require.NotEmpty(t, second.Rows)
	assert.NotEqual(t, first.Rows[0][0], second.Rows[0][0])

	mcpJSON[map[string]any](t, session, "update_saved_view", map[string]any{"source": source, "slug": view, "columns": "n"})
	stale, isError := mcpCall(t, session, "query_logs", args)
	assert.True(t, isError)
	assert.Contains(t, stale, "The saved view changed after the first page")
}

type mcpCount struct {
	TimeRange struct {
		Start string `json:"start"`
		End   string `json:"end"`
	} `json:"time_range"`
	Total       int64    `json:"total"`
	GroupBy     string   `json:"group_by"`
	GroupByType string   `json:"group_by_type"`
	Interval    string   `json:"interval"`
	Times       []string `json:"times"`
	Counts      []int64  `json:"counts"`
	Groups      []struct {
		Value  *string `json:"value"`
		Count  int64   `json:"count"`
		Counts []int64 `json:"counts"`
	} `json:"groups"`
	Others *struct {
		Count  int64   `json:"count"`
		Counts []int64 `json:"counts"`
	} `json:"others"`
	EmptyReason string   `json:"empty_reason"`
	Notes       []string `json:"notes"`
	Link        string   `json:"link"`
}

func countArgs(source string, extra map[string]any) map[string]any {
	start, end := fakeWindow()
	out := map[string]any{"source": source, "start": start, "end": end}
	for k, v := range extra {
		out[k] = v
	}
	return out
}

func total(counts []int64) int64 {
	var n int64
	for _, c := range counts {
		n += c
	}
	return n
}

func TestMCPCount_ATotalValuesAndIntervals(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)

	one := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, nil))
	assert.EqualValues(t, 15, one.Total)
	assert.Empty(t, one.Times)
	assert.Empty(t, one.Counts)
	assert.Nil(t, one.Groups)
	start, end := fakeWindow()
	assert.Equal(t, start, one.TimeRange.Start)
	assert.Equal(t, end, one.TimeRange.End)
	assert.Contains(t, one.Link, "/explore/logs/"+source)

	byLevel := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"group_by": "level"}))
	require.Len(t, byLevel.Groups, 2)
	require.NotNil(t, byLevel.Groups[0].Value)
	assert.Equal(t, "info", *byLevel.Groups[0].Value, "the most frequent value is first")
	assert.EqualValues(t, 12, byLevel.Groups[0].Count)
	assert.EqualValues(t, 3, byLevel.Groups[1].Count)
	assert.Empty(t, byLevel.Groups[0].Counts, "no intervals without over_time")
	assert.Nil(t, byLevel.Others)
	assert.Contains(t, byLevel.Link, "graph_group_by=level")
	assert.Equal(t, "LowCardinality(String)", byLevel.GroupByType, "the answer names the type of the group column")
	assert.Empty(t, one.GroupByType, "no type without a group column")

	top := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"group_by": "n", "max_groups": 5}))
	assert.Len(t, top.Groups, 5)
	assert.Equal(t, "UInt64", top.GroupByType, "a number comes as text in groups, and the type says that it is a number")
	require.NotNil(t, top.Others)
	assert.EqualValues(t, 10, top.Others.Count)
	assert.EqualValues(t, 15, top.Total)
	assert.Contains(t, strings.Join(top.Notes, " "), "others counts the rows of the rest")

	fine := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"over_time": true, "interval": "1s"}))
	assert.LessOrEqual(t, len(fine.Times), 100, "at most 100 intervals")
	assert.Len(t, fine.Counts, len(fine.Times))
	assert.EqualValues(t, 15, total(fine.Counts))
	assert.NotEqual(t, "1s", fine.Interval)
	assert.Contains(t, strings.Join(fine.Notes, " "), "so the interval is "+fine.Interval)

	coarse := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"over_time": true, "interval": "10m"}))
	assert.Equal(t, "10m0s", coarse.Interval)
	assert.Empty(t, coarse.Notes)
	assert.EqualValues(t, 15, total(coarse.Counts))

	auto := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"over_time": true}))
	assert.LessOrEqual(t, len(auto.Times), 100)
	assert.NotEmpty(t, auto.Interval)

	both := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"over_time": true, "interval": "10m", "group_by": "level"}))
	require.Len(t, both.Groups, 2)
	assert.Len(t, both.Groups[0].Counts, len(both.Times))
	assert.EqualValues(t, 12, total(both.Groups[0].Counts))
	assert.Empty(t, both.Counts)
}

func TestMCPCount_AnEmptyCountSaysWhyAndBadArgumentsAreRefused(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)

	filtered := mcpJSON[mcpCount](t, session, "count_logs", countArgs(source, map[string]any{"query": "matches_nothing"}))
	assert.Zero(t, filtered.Total)
	assert.Equal(t, "the_query_matched_nothing", filtered.EmptyReason)

	noData := mcpJSON[mcpCount](t, session, "count_logs", map[string]any{"source": source, "start": "2020-01-01T00:00:00Z", "end": "2020-01-02T00:00:00Z"})
	assert.Equal(t, "no_data_in_time_range", noData.EmptyReason)

	unknown := mcpJSON[mcpCount](t, session, "count_logs", map[string]any{"source": source, "query": "streams_failed", "start": "2020-01-01T00:00:00Z", "end": "2020-01-02T00:00:00Z"})
	assert.Equal(t, "unknown", unknown.EmptyReason)

	for name, tc := range map[string]struct {
		args map[string]any
		want string
	}{
		"groups without a column":   {countArgs(source, map[string]any{"max_groups": 5}), "only with group_by"},
		"an interval without time":  {countArgs(source, map[string]any{"interval": "1m"}), "only with over_time"},
		"not an interval":           {countArgs(source, map[string]any{"over_time": true, "interval": "soon"}), "length of time"},
		"too many groups":           {countArgs(source, map[string]any{"group_by": "level", "max_groups": 101}), "at most 100"},
		"an unknown column":         {countArgs(source, map[string]any{"group_by": "no_such_column"}), "no_such_column"},
		"a column without group_by": {countArgs(source, map[string]any{"group_by": "body"}), "The column body is not allowed as a group column. This source allows: level, n. Use get_source"},
		"a view and a query":        {countArgs(source, map[string]any{"saved_view": "v", "query": "n=1"}), "not the two"},
		"a view and a context":      {countArgs(source, map[string]any{"saved_view": "v", "context_columns": map[string]any{"pod": "a"}}), "its own context columns"},
		"a bad query":               {countArgs(source, map[string]any{"query": "no_such_column=1"}), "The query is not valid"},
		"a source out of reach":     {countArgs("no-such-source", nil), "There is no source"},
		"the data source fails":     {countArgs(source, map[string]any{"query": "data_source_fails"}), "Memory limit exceeded"},
	} {
		text, isError := mcpCall(t, session, "count_logs", tc.args)
		assert.True(t, isError, name)
		assert.Contains(t, text, tc.want, name)
		assert.NotContains(t, text, "internal error", name)
	}
}

func TestMCPLogs_ALongArgumentDoesNotMakeTheAnswerLong(t *testing.T) {
	f := newMCPToolsFixture(t)
	source, _ := f.logSource(t)
	session := f.adminSession(t)
	long := strings.Repeat("%", 300_000)

	text, _ := mcpCall(t, session, "query_logs", logArgs(source, map[string]any{"limit": 1, "max_bytes": 1024, "context_columns": map[string]any{"pod": long}}))
	assert.Less(t, len(text), 1024+(32<<10), "the answer does not carry the argument back")
	assert.NotContains(t, text, long[:1000])
	counted, _ := mcpCall(t, session, "count_logs", countArgs(source, map[string]any{"context_columns": map[string]any{"pod": long}}))
	assert.Less(t, len(counted), 4096)
	assert.NotContains(t, counted, long[:1000])

	short := mcpJSON[mcpLogs](t, session, "query_logs", logArgs(source, map[string]any{"limit": 1}))
	assert.NotEmpty(t, short.Link, "a link of a usual length is still there")
}
