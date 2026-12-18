package main

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

// checkDistributed reads a source over a Distributed table of two shards. Both
// shards are the seeded table, so every count is twice the seed. ClickHouse
// refuses a plain IN (SELECT ...) over such a table, which the grouped graph
// once had.
func checkDistributed(ctx context.Context, in *querysourcepb.Input, start, end string, fail func(string, ...any)) int {
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		fail("dial gRPC: %v", err)
		return 0
	}
	defer c.Close()

	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: in.GetSource().GetSlug()})
	if err != nil {
		fail("GetSource %s: %v", in.GetSource().GetSlug(), err)
		return 0
	}
	database, table := src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable()
	dist := table + "_dist"
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	for _, q := range []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, dist),
		fmt.Sprintf("CREATE TABLE %s.%s AS %s.%s ENGINE = Distributed(telescope_e2e, %s, %s)", database, dist, database, table, database, table),
	} {
		if err := exec(q); err != nil {
			fail("prepare the distributed table: %v", err)
			return 0
		}
	}
	defer func() { _ = exec(fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, dist)) }()

	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = src.GetSlug() + "-dist"
	cp.Name = src.GetName() + " (distributed)"
	cp.GetClickhouse().Table = dist
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()

	seed := in.GetSeed()
	want := 2 * int64(seed.GetTotal())

	hist, err := c.Query.Histogram(ctx, &telescopev1.QueryHistogramRequest{
		Source: created.GetSlug(), Start: start, End: end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		GroupColumn: proto.String("SeverityText"),
	})
	if err != nil {
		fail("QueryHistogram with groups on a distributed table: %v", err)
	} else {
		if hist.GetTotal() != want {
			fail("QueryHistogram on a distributed table counts %d, want %d", hist.GetTotal(), want)
		}
		var severity int64
		for _, s := range hist.GetSeries() {
			if s.GetGroup().GetStringValue() != seed.GetSeverity() {
				continue
			}
			for _, n := range s.GetCounts() {
				severity += n
			}
		}
		if severity != 2*int64(seed.GetSeverityCount()) {
			fail("QueryHistogram on a distributed table: %q has %d rows, want %d", seed.GetSeverity(), severity, 2*seed.GetSeverityCount())
		}
	}

	browsers, err := browsersOf(ctx, in)
	if err != nil {
		fail("count the browsers in ClickHouse: %v", err)
		return 1
	}
	facets, err := c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: created.GetSlug(), Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Columns: []string{"ServiceName", "SeverityText", "LogAttributes"},
	})
	if err != nil {
		fail("QueryFacets on a distributed table: %v", err)
	} else if facets.GetTotal() != want {
		fail("QueryFacets on a distributed table counts %d, want %d", facets.GetTotal(), want)
	} else {
		keys := 0
		for _, f := range facets.GetFacets() {
			sum := f.GetOther()
			for _, v := range f.GetValues() {
				sum += v.GetCount()
			}
			if f.Key == nil && sum != want {
				fail("QueryFacets on a distributed table: %s has %d rows, want %d", f.GetColumn(), sum, want)
			}
			if f.Key == nil {
				continue
			}
			keys++
			if f.GetKey() != "browser" {
				continue
			}
			for _, v := range f.GetValues() {
				if name := v.GetValue().GetStringValue(); v.GetCount() != 2*browsers[name] {
					fail("QueryFacets on a distributed table: browser %s has %d rows, want %d", name, v.GetCount(), 2*browsers[name])
				}
			}
		}
		if keys != 2 {
			fail("QueryFacets on a distributed table gives %d keys of the Map column, want 2", keys)
		}
	}
	found, err := c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: created.GetSlug(), Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Columns: []string{"LogAttributes"}, Key: proto.String("browser"), Search: "CHRO", NarrowQuery: "LogAttributes.browser = 'Chrome'",
	})
	if err != nil {
		fail("QueryFacets with a search on a distributed table: %v", err)
	} else if f := found.GetFacets(); len(f) != 1 || len(f[0].GetValues()) != 1 || f[0].GetValues()[0].GetCount() != 2*browsers["Chrome"] || f[0].GetValues()[0].GetNarrowed() != 2*browsers["Chrome"] || f[0].GetOther() != 0 {
		fail("a search on a distributed table gives %v, want Chrome with %d rows", f, 2*browsers["Chrome"])
	}
	one, err := c.Query.Facets(ctx, &telescopev1.QueryFacetsRequest{
		Source: created.GetSlug(), Start: start, End: end,
		Spec:    &telescopev1.QueryFacetsRequest_Query{Query: &telescopev1.HistogramQuery{}},
		Columns: []string{"ServiceName"}, Search: "n",
	})
	if err != nil {
		fail("QueryFacets with a search in a column on a distributed table: %v", err)
	} else if len(one.GetFacets()) != 1 || len(one.GetFacets()[0].GetValues()) == 0 {
		fail("a search in ServiceName on a distributed table gives %v", one.GetFacets())
	}
	return 4
}
