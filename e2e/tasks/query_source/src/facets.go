package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

type facetsEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Facets struct {
			Total   int64 `json:"total"`
			Columns []struct {
				Name   string  `json:"name"`
				Key    *string `json:"key"`
				Values []struct {
					Value    *string `json:"value"`
					Count    int64   `json:"count"`
					Narrowed *int64  `json:"narrowed"`
				} `json:"values"`
				Other     int64 `json:"other"`
				Truncated bool  `json:"truncated"`
			} `json:"columns"`
		} `json:"facets"`
	} `json:"data"`
	Errors     []string `json:"errors"`
	Validation struct {
		Result bool              `json:"result"`
		Fields map[string]string `json:"fields"`
	} `json:"validation"`
}

func checkUIFacets(ctx context.Context, in *querysourcepb.Input, sess *tele.Session, fail func(string, ...any)) int {
	seed := in.GetSeed()
	path := "/ui/v1/sources/" + in.GetSource().GetSlug() + "/facets"
	post := func(body map[string]any) (facetsEnvelope, bool) {
		body["from"], body["to"], body["context_columns"] = seed.GetFromMs(), seed.GetToMs(), map[string]any{}
		var env facetsEnvelope
		status, raw, err := sess.PostJSON(ctx, path, body)
		switch {
		case err != nil:
			fail("POST %s: %v", path, err)
		case status != 200:
			fail("POST %s: HTTP %d: %.300s", path, status, raw)
		case json.Unmarshal(raw, &env) != nil:
			fail("decode %s: %.300s", path, raw)
		default:
			return env, true
		}
		return env, false
	}
	checks := 0

	env, ok := post(map[string]any{"query": ""})
	if !ok {
		return checks
	}
	if !env.Result {
		fail("facets failed: %s", strings.Join(env.Errors, ", "))
		return checks
	}
	checks++
	f := env.Data.Facets
	if f.Total != int64(seed.GetTotal()) {
		fail("facets total is %d, want %d", f.Total, seed.GetTotal())
	}
	names := []string{}
	browsers := map[string]int64{}
	for _, c := range f.Columns {
		if c.Key != nil {
			names = append(names, c.Name+"."+*c.Key)
			for _, v := range c.Values {
				if *c.Key == "browser" && v.Value != nil {
					browsers[*v.Value] = v.Count
				}
			}
			continue
		}
		names = append(names, c.Name)
		var sum int64
		for _, v := range c.Values {
			sum += v.Count
		}
		if sum+c.Other != f.Total {
			fail("facet %s: values %d and other %d do not add up to the total %d", c.Name, sum, c.Other, f.Total)
		}
		if c.Name == "TraceId" {
			continue
		}
		want, value := map[string]int32{"SeverityText": seed.GetSeverityCount(), "ServiceName": seed.GetServiceCount()}[c.Name], map[string]string{"SeverityText": seed.GetSeverity(), "ServiceName": seed.GetService()}[c.Name]
		found := false
		for _, v := range c.Values {
			if v.Value != nil && *v.Value == value {
				found = true
				if v.Count != int64(want) {
					fail("facet %s=%s counts %d, want %d", c.Name, value, v.Count, want)
				}
			}
		}
		if !found {
			fail("facet %s has no value %s: %+v", c.Name, value, c.Values)
		}
	}
	slices.Sort(names)
	if want := []string{"LogAttributes.browser", "LogAttributes.username", "ServiceName", "SeverityText", "TraceId"}; !slices.Equal(names, want) {
		fail("facets are %v, want %v: the Map column gives one for each key", names, want)
	}

	// The values of a Map key, against the counts of ClickHouse itself.
	want, err := browsersOf(ctx, in)
	if err != nil {
		fail("count the browsers in ClickHouse: %v", err)
		return checks
	}
	if len(want) < 2 || !maps.Equal(browsers, want) {
		fail("facet LogAttributes.browser is %v, want %v", browsers, want)
	}

	// One of them as the panel selects it: every value keeps its count, and
	// only the selected one has rows left.
	picked := slices.Sorted(maps.Keys(want))[0]
	env, ok = post(map[string]any{"query": "", "facet_columns": []string{"LogAttributes"}, "narrow_query": fmt.Sprintf("LogAttributes.browser = '%s'", picked)})
	if ok {
		checks++
		if !env.Result || len(env.Data.Facets.Columns) != 2 {
			fail("facets of the Map column alone are its two keys: %+v", env)
		}
		for _, c := range env.Data.Facets.Columns {
			if c.Key == nil || *c.Key != "browser" {
				continue
			}
			for _, v := range c.Values {
				if v.Value == nil || v.Narrowed == nil {
					fail("a value of browser has no narrowed count: %+v", v)
					continue
				}
				left := int64(0)
				if *v.Value == picked {
					left = want[picked]
				}
				if *v.Narrowed != left || v.Count != want[*v.Value] {
					fail("under %s, browser %s counts %d / %d, want %d / %d", picked, *v.Value, *v.Narrowed, v.Count, left, want[*v.Value])
				}
			}
		}
	}

	env, ok = post(map[string]any{"query": fmt.Sprintf("SeverityText='%s'", seed.GetSeverity()), "facet_columns": []string{"SeverityText"}})
	if ok {
		checks++
		f := env.Data.Facets
		if !env.Result || len(f.Columns) != 1 || len(f.Columns[0].Values) != 1 || f.Columns[0].Values[0].Count != int64(seed.GetSeverityCount()) || f.Columns[0].Other != 0 {
			fail("a filter on the facet column leaves one value with every row: %+v", env)
		}
	}

	env, ok = post(map[string]any{"query": "", "facet_columns": []string{"SeverityText"}, "facet_limit": 1})
	if ok {
		checks++
		f := env.Data.Facets
		if !env.Result || len(f.Columns) != 1 || len(f.Columns[0].Values) != 1 || !f.Columns[0].Truncated || f.Columns[0].Other == 0 {
			fail("facet_limit 1 keeps one value, truncated, the rest in other: %+v", env)
		}
	}

	env, ok = post(map[string]any{"query": "", "facet_columns": []string{"Body"}})
	if ok {
		checks++
		if !env.Result || env.Validation.Result || !strings.Contains(env.Validation.Fields["facet_columns"], "not a facet") {
			fail("a column that is not a facet is refused: %+v", env)
		}
	}
	return checks
}

func browsersOf(ctx context.Context, in *querysourcepb.Input) (map[string]int64, error) {
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: in.GetSource().GetSlug()})
	if err != nil {
		return nil, err
	}
	rows, err := ch.QueryRows(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", fmt.Sprintf(
		"SELECT LogAttributes['browser'] AS b, count() FROM %s.%s WHERE mapContains(LogAttributes, 'browser') AND Timestamp >= fromUnixTimestamp64Milli(toInt64(%d)) AND Timestamp <= fromUnixTimestamp64Milli(toInt64(%d)) GROUP BY b FORMAT TabSeparated",
		src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable(), in.GetSeed().GetFromMs(), in.GetSeed().GetToMs()))
	if err != nil {
		return nil, err
	}
	out := map[string]int64{}
	for _, r := range rows {
		if len(r) != 2 {
			return nil, fmt.Errorf("unexpected row %q", r)
		}
		n, err := strconv.ParseInt(r[1], 10, 64)
		if err != nil {
			return nil, err
		}
		out[r[0]] = n
	}
	return out, nil
}

func checkGRPCFacets(ctx context.Context, c *client.Client, in *querysourcepb.Input, start, end string, fail func(string, ...any)) int {
	seed := in.GetSeed()
	slug := in.GetSource().GetSlug()
	checks := 0

	res, err := c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: slug, Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{Query: fmt.Sprintf("ServiceName='%s'", seed.GetService())}},
		Columns: []string{"ServiceName", "SeverityText"},
	})
	if err != nil {
		fail("QueryFacets: %v", err)
		return checks
	}
	checks++
	if res.GetTotal() != int64(seed.GetServiceCount()) {
		fail("QueryFacets total is %d, want the %d rows of %s", res.GetTotal(), seed.GetServiceCount(), seed.GetService())
	}
	if len(res.GetFacets()) != 2 || res.GetFacets()[0].GetColumn() != "ServiceName" || res.GetFacets()[1].GetColumn() != "SeverityText" {
		fail("QueryFacets gives the columns in the order asked: %v", res.GetFacets())
		return checks
	}
	svc := res.GetFacets()[0]
	if len(svc.GetValues()) != 1 || svc.GetValues()[0].GetValue().GetStringValue() != seed.GetService() || svc.GetValues()[0].GetCount() != int64(seed.GetServiceCount()) {
		fail("QueryFacets counts the filtered column under its own filter: %v", svc)
	}
	var sum int64
	for _, v := range res.GetFacets()[1].GetValues() {
		sum += v.GetCount()
	}
	if sum+res.GetFacets()[1].GetOther() != res.GetTotal() {
		fail("QueryFacets severity values %d and other %d do not add up to %d", sum, res.GetFacets()[1].GetOther(), res.GetTotal())
	}

	_, err = c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: slug, Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Columns: []string{"Body"},
	})
	checks++
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "not a facet") {
		fail("QueryFacets on a column that is not a facet is INVALID_ARGUMENT: %v", err)
	}

	_, err = c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: slug, Start: start, End: end,
		Spec:  &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Limit: proto.Int32(1001),
	})
	checks++
	if status.Code(err) != codes.InvalidArgument {
		fail("QueryFacets with limit 1001 for every column is INVALID_ARGUMENT: %v", err)
	}
	_, err = c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: slug, Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Columns: []string{"TraceId"}, Limit: proto.Int32(10001),
	})
	checks++
	if status.Code(err) != codes.InvalidArgument {
		fail("QueryFacets with limit 10001 is INVALID_ARGUMENT: %v", err)
	}
	return checks + checkManyValues(ctx, c, in, fail)
}

func checkManyValues(ctx context.Context, c *client.Client, in *querysourcepb.Input, fail func(string, ...any)) int {
	const sixHours = 6 * 3_600_000
	seed := in.GetSeed()
	start := time.UnixMilli(seed.GetFromMs() - sixHours).UTC().Format(time.RFC3339Nano)
	end := time.UnixMilli(seed.GetToMs() + sixHours).UTC().Format(time.RFC3339Nano)
	ask := func(req *telescopev1.QueryFacetsRequest) (*telescopev1.Facet, *telescopev1.QueryFacetsResponse) {
		req.Source, req.Start, req.End = in.GetSource().GetSlug(), start, end
		req.Spec = &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}}
		res, err := c.Query.Facets(ctx, req)
		if err != nil {
			fail("QueryFacets %v: %v", req, err)
			return nil, nil
		}
		if len(res.GetFacets()) != 1 {
			fail("QueryFacets %v gives %d facets, want 1", req, len(res.GetFacets()))
			return nil, nil
		}
		return res.GetFacets()[0], res
	}
	sum := func(f *telescopev1.Facet) (rows, narrowed int64) {
		for _, v := range f.GetValues() {
			rows += v.GetCount()
			narrowed += v.GetNarrowed()
		}
		return rows + f.GetOther(), narrowed + f.GetNarrowedOther()
	}
	checks := 0

	all, res := ask(&telescopev1.QueryFacetsRequest{
		Columns: []string{"TraceId"}, Limit: proto.Int32(10000),
		NarrowQuery: fmt.Sprintf("SeverityText = '%s'", seed.GetSeverity()),
	})
	if all == nil {
		return checks
	}
	checks++
	rows, narrowed := sum(all)
	if len(all.GetValues()) <= 1000 || all.GetTruncated() || rows != res.GetTotal() {
		fail("limit 10000 gives %d values of TraceId, truncated %v, %d of %d rows; want all of them, over 1000", len(all.GetValues()), all.GetTruncated(), rows, res.GetTotal())
	}
	if res.NarrowedTotal == nil || narrowed != res.GetNarrowedTotal() || narrowed == 0 || narrowed >= rows {
		fail("narrow_query: TraceId has %d narrowed rows, total %v of %d", narrowed, res.NarrowedTotal, rows)
	}

	const text = "47"
	matching, matchingRows := 0, int64(0)
	for _, v := range all.GetValues() {
		if strings.Contains(v.GetValue().GetStringValue(), text) {
			matching++
			matchingRows += v.GetCount()
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"TraceId"}, Search: text, Limit: proto.Int32(10)}); found != nil {
		checks++
		rows, _ := sum(found)
		if matching <= 10 || len(found.GetValues()) != 10 || !found.GetTruncated() || rows != matchingRows {
			fail("search %q gives %d values and %d rows with other, want 10 of %d and %d", text, len(found.GetValues()), rows, matching, matchingRows)
		}
		for _, v := range found.GetValues() {
			if !strings.Contains(v.GetValue().GetStringValue(), text) {
				fail("search %q gives the value %v", text, v)
			}
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"TraceId"}, Search: "it's \\ %_"}); found != nil {
		checks++
		if len(found.GetValues()) != 0 || found.GetOther() != 0 {
			fail("a search with no match gives %v", found)
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"LogAttributes"}, Key: proto.String("browser"), Search: "CHRO"}); found != nil {
		checks++
		if found.GetKey() != "browser" || len(found.GetValues()) != 1 || found.GetValues()[0].GetValue().GetStringValue() != "Chrome" || found.GetOther() != 0 {
			fail("search CHRO in the key browser gives %v, want Chrome alone", found)
		}
	}
	like := telescopev1.FacetSearchMode_FACET_SEARCH_MODE_LIKE
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"LogAttributes"}, Key: proto.String("browser"), Search: "chr_m%", SearchMode: like}); found != nil {
		checks++
		if len(found.GetValues()) != 1 || found.GetValues()[0].GetValue().GetStringValue() != "Chrome" || found.GetOther() != 0 {
			fail("search like chr_m%% in the key browser gives %v, want Chrome alone", found)
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"TraceId"}, Search: text, SearchMode: like}); found != nil {
		checks++
		if len(found.GetValues()) > 1 {
			fail("search like %s gives %v: a pattern is for the whole value", text, found)
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"TraceId"}, Search: text + `\%`, SearchMode: like}); found != nil {
		checks++
		if len(found.GetValues()) != 0 {
			fail("search like %s\\%% gives %v: an escaped sign is a plain character", text, found)
		}
	}
	if found, _ := ask(&telescopev1.QueryFacetsRequest{Columns: []string{"TraceId"}, Search: "%" + text + "%", SearchMode: like, Limit: proto.Int32(10000)}); found != nil {
		checks++
		if len(found.GetValues()) != matching {
			fail("search like %%%s%% gives %d values, want the %d that contain the text", text, len(found.GetValues()), matching)
		}
	}
	return checks
}
