package main

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

// checkTimeUnit reads the Status of a source over a table with integer time
// columns: nanoseconds get a warning, seconds do not.
func checkTimeUnit(ctx context.Context, in *querysourcepb.Input, fail func(string, ...any)) int {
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
	database, table := src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable()+"_integer_time"
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	defer func() { _ = exec(fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table)) }()
	for _, q := range []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table),
		fmt.Sprintf("CREATE TABLE %s.%s (ns UInt64, sec UInt64, Body String) ENGINE = MergeTree ORDER BY (ns, sec)", database, table),
		fmt.Sprintf("INSERT INTO %s.%s SELECT toUnixTimestamp64Nano(now64(9)), toUnixTimestamp(now()), 'line'", database, table),
	} {
		if err := exec(q); err != nil {
			fail("prepare the table with an integer time: %v", err)
			return 0
		}
	}

	checks := 0
	for column, warns := range map[string]bool{"ns": true, "sec": false} {
		cp := proto.Clone(src).(*telescopev1.Source)
		cp.Slug = src.GetSlug() + "-time-" + column
		cp.Name = src.GetName() + " (time in " + column + ")"
		spec := cp.GetClickhouse()
		spec.Table, spec.TimeColumn, spec.DateColumn = table, column, ""
		spec.SeverityColumn, spec.DefaultChosenColumns = "", []string{"Body"}
		spec.Columns = []*telescopev1.Column{
			{Name: "ns", Type: "UInt64"},
			{Name: "sec", Type: "UInt64"},
			{Name: "Body", Type: "String"},
		}
		created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
		if err != nil {
			fail("CreateSource %s: %v", cp.Slug, err)
			return checks
		}
		status, err := c.Sources.Status(ctx, &telescopev1.GetSourceStatusRequest{Slug: created.GetSlug()})
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
		if err != nil {
			fail("GetSourceStatus %s: %v", cp.Slug, err)
			return checks
		}
		found := false
		for _, b := range status.GetBlocks() {
			for _, item := range b.GetItems() {
				if b.GetKey() != "table" || item.GetLabel() != "Time column" {
					continue
				}
				found = true
				if item.GetWarning() != warns || strings.Contains(item.GetNote(), "nanoseconds") != warns {
					fail("GetSourceStatus %s: the time column %s has warning %v and the note %q", cp.Slug, column, item.GetWarning(), item.GetNote())
				}
			}
		}
		if !found {
			fail("GetSourceStatus %s says nothing about the time column: %v", cp.Slug, status.GetBlocks())
		}
		checks++
	}
	return checks
}
