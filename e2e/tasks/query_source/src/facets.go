package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

type facetsEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Facets struct {
			Total   int64 `json:"total"`
			Columns []struct {
				Name   string `json:"name"`
				Values []struct {
					Value *string `json:"value"`
					Count int64   `json:"count"`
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
	for _, c := range f.Columns {
		names = append(names, c.Name)
		var sum int64
		for _, v := range c.Values {
			sum += v.Count
		}
		if sum+c.Other != f.Total {
			fail("facet %s: values %d and other %d do not add up to the total %d", c.Name, sum, c.Other, f.Total)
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
	if strings.Join(names, ",") != "ServiceName,SeverityText" && strings.Join(names, ",") != "SeverityText,ServiceName" {
		fail("facets are %v, want the two facet columns of the source", names)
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
		fail("QueryFacets with limit 1001 is INVALID_ARGUMENT: %v", err)
	}
	return checks
}
