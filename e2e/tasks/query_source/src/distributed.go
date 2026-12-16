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
	return 1
}
