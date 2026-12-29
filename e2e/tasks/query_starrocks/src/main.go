package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/sr"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querystarrockspb "github.com/iamtelescope/telescope-e2e/tasks/query_starrocks"
)

const columns = "ts,level,service,message"

// A predicate that is true for every row and takes StarRocks about a minute
// to work out: a scalar subquery over three billion generated numbers.
const slowPredicate = "(SELECT sum(murmur_hash3_32(generate_series)) FROM TABLE(generate_series(1, 3000000000))) != 0"

type dataEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Rows    []json.RawMessage `json:"rows"`
		Message *string           `json:"message"`
		Windows []struct {
			Rows    int  `json:"rows"`
			Failed  bool `json:"failed"`
			Queries []struct {
				SQL string `json:"sql"`
			} `json:"queries"`
		} `json:"windows"`
	} `json:"data"`
	Errors []string `json:"errors"`
}

type graphEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Total int64 `json:"total"`
	} `json:"data"`
	Errors []string `json:"errors"`
}

type run struct {
	ctx      context.Context
	in       *querystarrockspb.Input
	sess     *tele.Session
	c        *client.Client
	start    string
	end      string
	failures []string
}

func (r *run) fail(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	sdk.Logger().Error("check failed", "detail", msg)
	r.failures = append(r.failures, msg)
}

func (r *run) body(extra map[string]any) map[string]any {
	src := r.in.GetSource()
	b := map[string]any{
		"from": src.GetFromMs(), "to": src.GetToMs(),
		"columns": columns, "query": "", "limit": 1000,
		"context_columns": map[string]any{},
	}
	for k, v := range extra {
		b[k] = v
	}
	return b
}

func (r *run) uiRows(slug string, extra map[string]any) (dataEnvelope, int, error) {
	path := "/ui/v1/sources/" + slug + "/data"
	status, raw, err := r.sess.PostJSON(r.ctx, path, r.body(extra))
	if err != nil {
		return dataEnvelope{}, 0, fmt.Errorf("POST %s: %w", path, err)
	}
	if status != 200 {
		return dataEnvelope{}, 0, fmt.Errorf("POST %s: HTTP %d: %.300s", path, status, raw)
	}
	var env dataEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return dataEnvelope{}, 0, fmt.Errorf("decode %s: %w", path, err)
	}
	if !env.Result {
		return dataEnvelope{}, 0, fmt.Errorf("%s failed: %s", path, strings.Join(env.Errors, ", "))
	}
	return env, len(raw), nil
}

// 1. The rows, two filters and the histogram total through /ui/v1, for the
// source named by slug. Each row must also carry a time inside the window: a
// source that read seconds as milliseconds would still count the rows right
// and put every one of them in January 1970.
func (r *run) checkUI(slug string) int {
	src := r.in.GetSource()
	checks := 0
	for _, c := range []struct {
		flyql string
		want  int32
	}{
		{"", src.GetTotal()},
		{"level='ERROR'", src.GetErrorCount()},
		{"service='api'", src.GetApiCount()},
		{"level='ERROR' and service='api'", src.GetErrorCount() / 2},
	} {
		env, _, err := r.uiRows(slug, map[string]any{"query": c.flyql})
		if err != nil {
			r.fail("%s: query %q: %v", slug, c.flyql, err)
			continue
		}
		checks++
		if len(env.Data.Rows) != int(c.want) {
			r.fail("%s: query %q returned %d rows, want %d", slug, c.flyql, len(env.Data.Rows), c.want)
		}
		for _, raw := range env.Data.Rows {
			var row struct {
				Time struct {
					Unixtime int64 `json:"unixtime"`
				} `json:"time"`
			}
			if err := json.Unmarshal(raw, &row); err != nil || row.Time.Unixtime < src.GetFromMs() || row.Time.Unixtime >= src.GetToMs() {
				r.fail("%s: query %q returned a row with the time %d ms, outside the window [%d, %d)",
					slug, c.flyql, row.Time.Unixtime, src.GetFromMs(), src.GetToMs())
				break
			}
		}
	}

	path := "/ui/v1/sources/" + slug + "/graph-data"
	status, raw, err := r.sess.PostJSON(r.ctx, path, map[string]any{
		"from": src.GetFromMs(), "to": src.GetToMs(),
		"query": "", "group_by": "", "context_columns": map[string]any{},
	})
	var env graphEnvelope
	switch {
	case err != nil:
		r.fail("POST %s: %v", path, err)
	case status != 200:
		r.fail("POST %s: HTTP %d: %.300s", path, status, raw)
	case json.Unmarshal(raw, &env) != nil || !env.Result:
		r.fail("%s: graph-data failed: %.300s", slug, raw)
	default:
		checks++
		if env.Data.Total != int64(src.GetTotal()) {
			r.fail("%s: graph-data total is %d, want %d", slug, env.Data.Total, src.GetTotal())
		}
	}
	return checks
}

func (r *run) grpcMessages(slug string, pageSize int32) (map[string]int, error) {
	seen := map[string]int{}
	for row, err := range r.c.Query.LogsAll(r.ctx, &telescopev1.QueryLogsRequest{
		Source: slug, Start: r.start, End: r.end, PageSize: pageSize,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns: proto.String(columns),
		}},
	}) {
		if err != nil {
			return nil, err
		}
		v, _ := row.Get("message")
		// The large rows are "<n>-xxxx…"; the small ones "line <n>". Either
		// way the part before the long tail names the row.
		id, _, _ := strings.Cut(fmt.Sprint(v), "-")
		seen[id]++
	}
	return seen, nil
}

func (r *run) once(what string, seen map[string]int, want int32) {
	if len(seen) != int(want) {
		r.fail("%s returned %d different rows over its pages, want %d", what, len(seen), want)
	}
	for id, n := range seen {
		if n != 1 {
			r.fail("%s returned row %q %d times", what, id, n)
		}
	}
}

// 2. The same rows over gRPC, in small pages, and the histogram by level. The
// pages are where the time of a row turns into the end of the next window, so
// a wrong unit of time would lose or repeat rows here. The intervals of the
// histogram must lie in the window for the same reason as the rows of /ui/v1.
func (r *run) checkGRPC(slug string) int {
	src := r.in.GetSource()
	checks := 0
	if seen, err := r.grpcMessages(slug, 7); err != nil {
		r.fail("%s: QueryLogs: %v", slug, err)
	} else {
		checks++
		r.once(slug+": QueryLogs", seen, src.GetTotal())
	}

	hist, err := r.c.Query.Histogram(r.ctx, &telescopev1.QueryHistogramRequest{
		Source: slug, Start: r.start, End: r.end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		GroupColumn: proto.String("level"),
	})
	if err != nil {
		r.fail("%s: QueryHistogram: %v", slug, err)
		return checks
	}
	checks++
	if hist.GetTotal() != int64(src.GetTotal()) {
		r.fail("%s: QueryHistogram total is %d, want %d", slug, hist.GetTotal(), src.GetTotal())
	}
	for _, bt := range hist.GetBucketTimes() {
		if ms := bt.AsTime().UnixMilli(); ms < src.GetFromMs() || ms > src.GetToMs() {
			r.fail("%s: QueryHistogram has an interval at %s, outside the window", slug, bt.AsTime().Format(time.RFC3339))
			break
		}
	}
	var errorRows int64
	for _, s := range hist.GetSeries() {
		if s.GetGroup().GetStringValue() != "ERROR" {
			continue
		}
		for _, n := range s.GetCounts() {
			errorRows += n
		}
	}
	if errorRows != int64(src.GetErrorCount()) {
		r.fail("%s: QueryHistogram series ERROR has %d rows, want %d", slug, errorRows, src.GetErrorCount())
	}

	facets, err := r.c.Query.Facets(r.ctx, &telescopev1.QueryFacetsRequest{
		Source: slug, Start: r.start, End: r.end,
		Spec: &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
	})
	if err != nil {
		r.fail("%s: QueryFacets: %v", slug, err)
		return checks
	}
	checks++
	if facets.GetTotal() != int64(src.GetTotal()) {
		r.fail("%s: QueryFacets total is %d, want %d", slug, facets.GetTotal(), src.GetTotal())
	}
	var facetErrors int64 = -1
	keyRows := map[string]int64{}
	for _, f := range facets.GetFacets() {
		var sum int64
		for _, v := range f.GetValues() {
			sum += v.GetCount()
			if f.GetColumn() == "level" && v.GetValue().GetStringValue() == "ERROR" {
				facetErrors = v.GetCount()
			}
		}
		if f.Key != nil {
			keyRows[f.GetKey()] = sum + f.GetOther()
			continue
		}
		if sum+f.GetOther() != facets.GetTotal() {
			r.fail("%s: QueryFacets %s: %d + %d other, total %d", slug, f.GetColumn(), sum, f.GetOther(), facets.GetTotal())
		}
	}
	total := int64(src.GetTotal())
	if len(keyRows) != 2 || keyRows["http.method"] != total || keyRows["seq"] != (total+1)/2 {
		r.fail("%s: QueryFacets keys of the MAP column have rows %v, want http.method in %d and seq in %d", slug, keyRows, total, (total+1)/2)
	}
	if len(facets.GetFacets()) != 4 || facetErrors != int64(src.GetErrorCount()) {
		r.fail("%s: QueryFacets level ERROR has %d rows, want %d, in %v", slug, facetErrors, src.GetErrorCount(), facets.GetFacets())
	}
	checks += r.checkFacetSearch(slug)
	return checks
}

func (r *run) checkFacetSearch(slug string) int {
	checks := 0
	for _, tc := range []struct {
		column, search string
		key            *string
		want           int
		like           bool
	}{
		{"level", "err", nil, 1, false},
		{"level", "it's \\ %_", nil, 0, false},
		{"attrs", "ge", proto.String("http.method"), 1, false},
		{"level", "err", nil, 0, true},
		{"level", "err__", nil, 1, true},
		{"attrs", "g%", proto.String("http.method"), 1, true},
	} {
		mode := telescopev1.FacetSearchMode_FACET_SEARCH_MODE_UNSPECIFIED
		if tc.like {
			mode = telescopev1.FacetSearchMode_FACET_SEARCH_MODE_LIKE
		}
		res, err := r.c.Query.Facets(r.ctx, &telescopev1.QueryFacetsRequest{
			Source: slug, Start: r.start, End: r.end, Columns: []string{tc.column}, Key: tc.key, Search: tc.search, SearchMode: mode,
			Limit: proto.Int32(10000), NarrowQuery: "level = 'ERROR'",
			Spec: &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		})
		if err != nil {
			r.fail("%s: QueryFacets search %q in %s: %v", slug, tc.search, tc.column, err)
			continue
		}
		checks++
		if res.GetNarrowedTotal() != int64(r.in.GetSource().GetErrorCount()) {
			r.fail("%s: QueryFacets narrowed total is %d, want %d", slug, res.GetNarrowedTotal(), r.in.GetSource().GetErrorCount())
		}
		got := 0
		for _, f := range res.GetFacets() {
			got += len(f.GetValues())
			if f.GetOther() != 0 || (tc.key != nil && f.GetKey() != *tc.key) {
				r.fail("%s: QueryFacets search %q in %s gives %v", slug, tc.search, tc.column, f)
			}
		}
		if got != tc.want {
			r.fail("%s: QueryFacets search %q in %s gives %d values, want %d: %v", slug, tc.search, tc.column, got, tc.want, res.GetFacets())
		}
	}
	return checks
}

// 3. The timeout of a source, on a copy so that the 1s limit touches nothing
// else.
func (r *run) checkTimeout() int {
	slug := r.in.GetSource().GetSlug()
	src, err := r.c.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		r.fail("GetSource %s: %v", slug, err)
		return 0
	}
	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = slug + "-timeout"
	cp.Name = src.GetName() + " (timeout)"
	created, err := r.c.Sources.Create(r.ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		r.fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = r.c.Sources.Delete(context.WithoutCancel(r.ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()
	if _, err := r.c.Guardrails.Update(r.ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{
			Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: created.GetSlug()},
			Timeout:  durationpb.New(time.Second),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
	}); err != nil {
		r.fail("UpdateGuardrails timeout=1s: %v", err)
		return 0
	}

	started := time.Now()
	_, err = r.c.Query.Logs(r.ctx, &telescopev1.QueryLogsRequest{
		Source: created.GetSlug(), Start: r.start, End: r.end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns: proto.String(columns), RawQuery: slowPredicate,
		}},
	})
	took := time.Since(started)
	want := "The query ran out of time: the timeout is 1s on source " + created.GetSlug() + "."
	var e *client.Error
	switch {
	case err == nil:
		r.fail("a query that needs a minute came back under a 1s timeout")
	case !errors.As(err, &e) || !errors.Is(err, client.ErrDeadlineExceeded):
		r.fail("a query over the timeout: want DEADLINE_EXCEEDED, got %v", err)
	case e.Message != want:
		r.fail("timeout message %q, want %q", e.Message, want)
	case took > 5*time.Second:
		r.fail("the 1s timeout took %s to stop the query", took.Round(time.Millisecond))
	}
	return 1
}

// running is how many queries StarRocks works on now. Nothing else uses this
// StarRocks, and the statement that asks is not in its own answer.
func (r *run) running() (int, error) {
	out, err := sr.Exec(r.ctx, r.in.GetStarrocks().GetContainerName(), "SHOW PROC '/current_queries'")
	if err != nil {
		return 0, err
	}
	n := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n, nil
}

func (r *run) settle(what string) bool {
	for range 100 {
		n, err := r.running()
		if err != nil {
			r.fail("ask StarRocks what runs: %v", err)
			return false
		}
		if n == 0 {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	r.fail("%s: a query still runs in StarRocks after 10s", what)
	return false
}

// 4. A caller that leaves. The check before this one left a query that
// Telescope stopped at its timeout; settle waits until StarRocks is idle, so
// the query seen below is the one this check started.
func (r *run) checkClientGone() int {
	if !r.settle("before the check of a caller that leaves") {
		return 0
	}
	reqCtx, drop := context.WithCancel(r.ctx)
	defer drop()
	done := make(chan error, 1)
	go func() {
		_, _, err := r.sess.PostJSON(reqCtx, "/ui/v1/sources/"+r.in.GetSource().GetSlug()+"/data",
			r.body(map[string]any{"raw_query": slowPredicate, "limit": 1}))
		done <- err
	}()

	started := false
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		n, err := r.running()
		if err != nil {
			r.fail("ask StarRocks what runs: %v", err)
			return 0
		}
		if n > 0 {
			started = true
			break
		}
	}
	if !started {
		drop()
		r.fail("the slow query did not start in StarRocks in 5s (%v)", <-done)
		return 0
	}
	drop()
	<-done
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		n, err := r.running()
		if err != nil {
			r.fail("ask StarRocks what runs: %v", err)
			return 0
		}
		if n == 0 {
			return 1
		}
	}
	r.fail("the query still runs in StarRocks 5s after its caller left: the limit on queries at one time does not see it")
	return 1
}

// 5. The budget of bytes of a read, over rows of 400 KB.
func (r *run) checkReadBudget() int {
	src := r.in.GetSource()
	env, size, err := r.uiRows(src.GetFatSlug(), nil)
	switch {
	case err != nil:
		r.fail("read of large rows: %v", err)
	case len(env.Data.Rows) == 0 || len(env.Data.Rows) >= int(src.GetFatRows()):
		r.fail("/ui/v1 returned %d of %d large rows: the budget of bytes did not cut the read", len(env.Data.Rows), src.GetFatRows())
	case size > 40<<20:
		r.fail("/ui/v1 answered with %d bytes, over the budget", size)
	case env.Data.Message == nil || !strings.Contains(*env.Data.Message, "size limit"):
		r.fail("/ui/v1 cut the answer to %d rows and did not say so", len(env.Data.Rows))
	}

	seen, err := r.grpcMessages(src.GetFatSlug(), 1000)
	if err != nil {
		r.fail("QueryLogs over large rows: %v", err)
		return 1
	}
	r.once("QueryLogs over large rows", seen, src.GetFatRows())
	return 1
}

// 6. The rows are looked for from the newest back, in windows that grow: the
// rows lie just under an hour before the end of the range, so the first
// windows are empty. The one that fills the page ends the search, and one more
// read completes the rows of its last time. Each comes back with its SQL.
func (r *run) checkWindows() int {
	slug := r.in.GetSource().GetSlug()
	env, _, err := r.uiRows(slug, map[string]any{"limit": 5})
	if err != nil {
		r.fail("windowed read: %v", err)
		return 1
	}
	if len(env.Data.Rows) != 5 {
		r.fail("windowed read returned %d rows, want 5", len(env.Data.Rows))
	}
	if n := len(env.Data.Windows); n < 3 {
		r.fail("the read was done in %d window(s), want several", n)
	}
	for i, w := range env.Data.Windows {
		found := i >= len(env.Data.Windows)-2
		if w.Failed || (w.Rows > 0) != found {
			r.fail("window %d: failed=%t with %d rows; only the last two have rows", i+1, w.Failed, w.Rows)
		}
		if len(w.Queries) != 1 || !strings.Contains(w.Queries[0].SQL, "SELECT") {
			r.fail("window %d came without its SQL: %+v", i+1, w.Queries)
		}
	}
	return 1
}

// 7. Scope fields over a generic source, both on the same table as the logs:
// the values, their case, a field that depends on another, and the reads.
func (r *run) checkScope() int {
	src := r.in.GetSource()
	logs, err := r.c.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: src.GetSlug()})
	if err != nil {
		r.fail("GetSource %s: %v", src.GetSlug(), err)
		return 0
	}
	generic := proto.Clone(logs).(*telescopev1.Source)
	generic.Slug, generic.Name = src.GetSlug()+"-values", logs.GetName()+" (values)"
	generic.Type = telescopev1.SourceType_SOURCE_TYPE_GENERIC
	generic.GetStarrocks().TimeColumn, generic.GetStarrocks().SeverityColumn = "", ""

	scoped := proto.Clone(logs).(*telescopev1.Source)
	scoped.Slug, scoped.Name = src.GetSlug()+"-scoped", logs.GetName()+" (scoped)"
	scoped.GetStarrocks().Scope = []*telescopev1.ScopeField{
		{Column: "service", Required: true, Values: &telescopev1.ScopeField_Source{Source: &telescopev1.ScopeValueSource{
			Source: generic.Slug, Column: "service",
		}}},
		{Column: "message", DependsOn: "service", Values: &telescopev1.ScopeField_Source{Source: &telescopev1.ScopeValueSource{
			Source: generic.Slug, Column: "message", Filter: "level = 'ERROR'", LetterCase: telescopev1.ScopeValueCase_SCOPE_VALUE_CASE_UPPER,
		}}},
	}
	timeColumn := logs.GetStarrocks().GetTimeColumn()
	scoped.GetStarrocks().OrderBy = "`" + timeColumn + "` DESC, `service` DESC"
	for _, s := range []*telescopev1.Source{generic, scoped} {
		if _, err := r.c.Sources.Create(r.ctx, &telescopev1.CreateSourceRequest{Source: s}); err != nil {
			r.fail("CreateSource %s: %v", s.GetSlug(), err)
			return 0
		}
		defer func() {
			_ = r.c.Sources.Delete(context.WithoutCancel(r.ctx), &telescopev1.DeleteSourceRequest{Slug: s.GetSlug()})
		}()
	}

	values := func(column, search string, chosen map[string]string) (string, int32) {
		res, err := r.c.Query.ScopeValues(r.ctx, &telescopev1.QueryScopeValuesRequest{
			Source: scoped.GetSlug(), Column: column, Search: search, ContextColumns: chosen,
		})
		if err != nil {
			r.fail("QueryScopeValues %s: %v", column, err)
			return "", 0
		}
		return strings.Join(res.GetValues(), ","), int32(res.GetTotal())
	}
	if got, total := values("service", "", nil); got != "api,worker" || total != 2 {
		r.fail("values of service are %q (%d), want api,worker", got, total)
	}
	if _, total := values("message", "", nil); total != src.GetErrorCount() {
		r.fail("message has %d values, want the %d of the filter", total, src.GetErrorCount())
	}
	api := map[string]string{"service": "api"}
	if _, total := values("message", "", api); total != src.GetErrorCount()/2 {
		r.fail("message has %d values under service=api, want %d", total, src.GetErrorCount()/2)
	}
	if got, total := values("message", "line 1", api); got != "LINE 15" || total != 1 {
		r.fail("search in upper case values gave %q (%d), want LINE 15", got, total)
	}

	logsOf := func(query string, scope map[string]string) (int, error) {
		res, err := r.c.Query.Logs(r.ctx, &telescopev1.QueryLogsRequest{
			Source: scoped.GetSlug(), Start: r.start, End: r.end, PageSize: 1000,
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
				Columns: proto.String(columns), Query: query, ContextColumns: scope,
			}},
		})
		return len(res.GetRows()), err
	}
	if _, err := logsOf("", nil); !errors.Is(err, client.ErrInvalidArgument) {
		r.fail("a read without the required scope field: want INVALID_ARGUMENT, got %v", err)
	}
	if _, err := logsOf("service = 'worker'", api); !errors.Is(err, client.ErrInvalidArgument) {
		r.fail("a query on a scope column: want INVALID_ARGUMENT, got %v", err)
	}
	if n, err := logsOf("", api); err != nil || n != int(src.GetApiCount()) {
		r.fail("the scope service=api returned %d rows (%v), want %d", n, err, src.GetApiCount())
	}
	hist, err := r.c.Query.Histogram(r.ctx, &telescopev1.QueryHistogramRequest{
		Source: scoped.GetSlug(), Start: r.start, End: r.end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{ContextColumns: api}},
	})
	if err != nil || hist.GetTotal() != int64(src.GetApiCount()) {
		r.fail("the histogram of the scope counts %d (%v), want %d", hist.GetTotal(), err, src.GetApiCount())
	}
	return 1
}

// 8. A row filter: a condition of the source that every read gets, in its own
// parentheses, and that StarRocks itself checks when the source is saved.
func (r *run) checkRowFilter() int {
	src := r.in.GetSource()
	logs, err := r.c.Sources.Get(r.ctx, &telescopev1.GetSourceRequest{Slug: src.GetSlug()})
	if err != nil {
		r.fail("GetSource %s: %v", src.GetSlug(), err)
		return 0
	}
	cp := proto.Clone(logs).(*telescopev1.Source)
	cp.Slug, cp.Name = src.GetSlug()+"-row-filter", logs.GetName()+" (row filter)"
	cp.GetStarrocks().RowFilter = "no_such_column = 1"
	if _, err := r.c.Sources.Create(r.ctx, &telescopev1.CreateSourceRequest{Source: cp}); !errors.Is(err, client.ErrInvalidArgument) {
		r.fail("a row filter that StarRocks does not accept: want INVALID_ARGUMENT, got %v", err)
	}
	cp.GetStarrocks().RowFilter = "level = 'ERROR' OR level = 'NO SUCH LEVEL'"
	if _, err := r.c.Sources.Create(r.ctx, &telescopev1.CreateSourceRequest{Source: cp}); err != nil {
		r.fail("CreateSource %s: %v", cp.GetSlug(), err)
		return 0
	}
	defer func() {
		_ = r.c.Sources.Delete(context.WithoutCancel(r.ctx), &telescopev1.DeleteSourceRequest{Slug: cp.GetSlug()})
	}()
	for _, raw := range []string{"", "1 = 1 OR 2 = 2"} {
		res, err := r.c.Query.Logs(r.ctx, &telescopev1.QueryLogsRequest{
			Source: cp.GetSlug(), Start: r.start, End: r.end, PageSize: 1000,
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String(columns), RawQuery: raw}},
		})
		if err != nil || len(res.GetRows()) != int(src.GetErrorCount()) {
			r.fail("the row filter with the raw query %q returned %d rows (%v), want %d", raw, len(res.GetRows()), err, src.GetErrorCount())
		}
	}
	hist, err := r.c.Query.Histogram(r.ctx, &telescopev1.QueryHistogramRequest{
		Source: cp.GetSlug(), Start: r.start, End: r.end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
	})
	if err != nil || hist.GetTotal() != int64(src.GetErrorCount()) {
		r.fail("the histogram of the row filter counts %d (%v), want %d", hist.GetTotal(), err, src.GetErrorCount())
	}
	return 1
}

type queryStarRocks struct{}

func (queryStarRocks) Execute(ctx context.Context, in *querystarrockspb.Input) (*querystarrockspb.Output, error) {
	username := in.GetUsername()
	if username == "" {
		username = "telescope"
	}
	password := in.GetPassword()
	if password == "" {
		password = "telescope"
	}
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	if in.GetSource().GetSlug() == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	if in.GetStarrocks().GetContainerName() == "" {
		return nil, fmt.Errorf("starrocks dependency missing")
	}

	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())
	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()

	r := &run{
		ctx: ctx, in: in, sess: sess, c: c,
		start: time.UnixMilli(in.GetSource().GetFromMs()).UTC().Format(time.RFC3339Nano),
		end:   time.UnixMilli(in.GetSource().GetToMs()).UTC().Format(time.RFC3339Nano),
	}
	checks := 0
	// The table with a DATETIME time column, then the one with a BIGINT of
	// seconds: the same rows, so the same expectations.
	for _, slug := range []string{in.GetSource().GetSlug(), in.GetSource().GetUnixSlug()} {
		checks += r.checkUI(slug)
		checks += r.checkGRPC(slug)
	}
	checks += r.checkWindows()
	checks += r.checkScope()
	checks += r.checkRowFilter()
	checks += r.checkTimeout()
	checks += r.checkClientGone()
	checks += r.checkReadBudget()

	if len(r.failures) > 0 {
		return nil, fmt.Errorf("%d check(s) failed:\n  %s", len(r.failures), strings.Join(r.failures, "\n  "))
	}
	sdk.Logger().Info("starrocks rows read back through telescope", "checks", checks)
	return &querystarrockspb.Output{ChecksPassed: int32(checks)}, nil
}

func main() {
	sdk.RunProto[*querystarrockspb.Input, *querystarrockspb.Output](queryStarRocks{})
}
