package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	seedlogspb "github.com/iamtelescope/telescope-e2e/tasks/seed_logs"
)

// One log line to write. Timestamps are assigned at run time (see below), so a
// row only carries what is being asserted about it.
type row struct {
	service  string
	severity string
	number   int
	body     string
}

/*
The fixture.

Chosen so each assertion downstream isolates a different thing: a severity that
covers some rows but not all, a service that does the same over a different
axis, and one body that exactly one row carries. A filter that returned
everything, or nothing, or the wrong subset fails at least one of them.
*/
var fixture = []row{
	{"checkout", "ERROR", 17, "payment gateway timeout"},
	{"checkout", "ERROR", 17, "payment gateway timeout"},
	{"checkout", "ERROR", 17, "card declined by issuer"},
	{"checkout", "INFO", 9, "order placed"},
	{"checkout", "INFO", 9, "order placed"},
	{"search", "WARN", 13, "slow query on index"},
	{"search", "INFO", 9, "query served from cache"},
	{"billing", "INFO", 9, "invoice generated"},
}

const (
	assertedSeverity = "ERROR"
	assertedService  = "checkout"
	uniqueBody       = "invoice generated"
)

type seedLogs struct{}

func (seedLogs) Execute(ctx context.Context, in *seedlogspb.Input) (*seedlogspb.Output, error) {
	host := in.GetClickhouse().GetHost()
	if host == "" {
		return nil, fmt.Errorf("clickhouse dependency missing")
	}
	database := in.GetSource().GetDatabase()
	table := in.GetSource().GetTable()
	if database == "" || table == "" {
		return nil, fmt.Errorf("source dependency missing (no database/table)")
	}

	if in.GetFixture() == seedlogspb.Fixture_FIXTURE_GOLDEN {
		return seedGolden(ctx, in, database, table)
	}

	/*
	 * Rows are dated relative to NOW, one minute apart ending a minute ago.
	 *
	 * Ending a minute back keeps the last row comfortably inside the window even
	 * if the clock skews between here and the container. (The table used to
	 * carry a week-long TTL, which made a fixed historical timestamp impossible;
	 * that is gone -- see prepare_clickhouse_source -- but relative stamps still
	 * suit a fixture that is regenerated on every run.)
	 */
	now := time.Now().UTC()
	last := now.Add(-1 * time.Minute)
	first := last.Add(-time.Duration(len(fixture)-1) * time.Minute)

	values := make([]string, 0, len(fixture))
	for i, r := range fixture {
		ts := first.Add(time.Duration(i) * time.Minute)
		values = append(values, fmt.Sprintf(
			"(fromUnixTimestamp64Milli(toInt64(%d)), '%s', '%s', %d, '%s', map('seq', '%d'))",
			ts.UnixMilli(), r.service, r.severity, r.number, escape(r.body), i,
		))
	}

	query := fmt.Sprintf(
		"INSERT INTO %s.%s (Timestamp, ServiceName, SeverityText, SeverityNumber, Body, LogAttributes) VALUES %s",
		database, table, strings.Join(values, ", "),
	)

	log := sdk.Logger()
	log.Info("seeding log rows",
		"database", database, "table", table, "rows", len(fixture),
		"from", first.Format(time.RFC3339), "to", last.Format(time.RFC3339))

	if _, err := ch.Exec(ctx, host, int(in.GetClickhouse().GetHttpPort()),
		in.GetSource().GetWriteUsername(), in.GetSource().GetWritePassword(), query); err != nil {
		return nil, fmt.Errorf("insert fixture: %w", err)
	}

	// A margin either side, so a query for the window cannot miss an edge row to
	// rounding or a second of clock skew.
	fromMs := first.Add(-1 * time.Minute).UnixMilli()
	toMs := last.Add(1 * time.Minute).UnixMilli()

	out := &seedlogspb.Output{
		FromMs:         fromMs,
		ToMs:           toMs,
		Total:          int32(len(fixture)),
		Severity:       assertedSeverity,
		SeverityCount:  int32(count(func(r row) bool { return r.severity == assertedSeverity })),
		Service:        assertedService,
		ServiceCount:   int32(count(func(r row) bool { return r.service == assertedService })),
		UniqueBody:     uniqueBody,
		UniqueSeverity: severityOf(uniqueBody),
	}

	// A fixture edited into ambiguity would make the single-row assertion pass
	// for the wrong reason, so it is checked here rather than trusted.
	if n := count(func(r row) bool { return r.body == uniqueBody }); n != 1 {
		return nil, fmt.Errorf("fixture invalid: %q appears %d times, must appear exactly once", uniqueBody, n)
	}

	log.Info("log rows seeded",
		"total", out.Total, "severity", out.Severity, "severityCount", out.SeverityCount,
		"service", out.Service, "serviceCount", out.ServiceCount)
	return out, nil
}

func severityOf(body string) string {
	for _, r := range fixture {
		if r.body == body {
			return r.severity
		}
	}
	return ""
}

func count(pred func(row) bool) int {
	n := 0
	for _, r := range fixture {
		if pred(r) {
			n++
		}
	}
	return n
}

// The fixture is a constant in this file, not user input -- this is here so an
// apostrophe in a future body cannot silently produce invalid SQL.
func escape(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

func main() {
	sdk.RunProto[*seedlogspb.Input, *seedlogspb.Output](seedLogs{})
}
