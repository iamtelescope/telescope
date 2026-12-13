package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/fixtures"
	"github.com/iamtelescope/telescope-e2e/internal/ch"
	seedlogspb "github.com/iamtelescope/telescope-e2e/tasks/seed_logs"
)

const (
	// How much of the dump the assertions look at. Small on purpose: the
	// browser counts rows on screen, so the window has to hold fewer of them
	// than the explorer will render.
	assertWindowRows = 30
	// The explorer's own default, from ui/src/explorer/useExplorerState.ts. A
	// window wider than this would silently truncate and every count would be
	// off by however many rows did not fit.
	explorerDefaultLimit = 50
)

/*
The golden dump: six hours of the synthetic demo stream, committed as an
artifact and loaded verbatim.

It exists for a different job than the inline fixture. Eight hand-picked rows
prove a filter narrows correctly; they cannot show what the product looks like
in use, and a screenshot of them would sell nobody anything. This is what
documentation is shot against, and running the assertions over it as well keeps
it honest -- an unloadable dump fails the suite rather than being discovered
later by whoever tries to take a screenshot.

The expectations it reports are MEASURED from what ClickHouse stored, never
computed from the file. A count derived from the artifact would still be
reported if the insert had silently dropped every row.
*/
func seedGolden(ctx context.Context, in *seedlogspb.Input, database, table string) (*seedlogspb.Output, error) {
	log := sdk.Logger()

	window, err := fixtures.OtelLogsWindow()
	if err != nil {
		return nil, err
	}

	host := in.GetClickhouse().GetHost()
	port := int(in.GetClickhouse().GetHttpPort())

	log.Info("loading golden log dump",
		"database", database, "table", table,
		"rows", window.Rows, "from", window.From, "to", window.To,
		"bytes", len(fixtures.OtelLogsGzip))

	insert := fmt.Sprintf("INSERT INTO %s.%s FORMAT JSONEachRow", database, table)
	if err := ch.InsertGzip(ctx, host, port,
		in.GetSource().GetWriteUsername(), in.GetSource().GetWritePassword(),
		insert, fixtures.OtelLogsGzip); err != nil {
		return nil, fmt.Errorf("load golden dump: %w", err)
	}

	// Everything below reads as the READ user -- the one Telescope itself uses.
	// The write user is granted INSERT and nothing else, and checking the load
	// through the same account that performed it would prove less anyway.
	read := func(query string) ([]string, error) {
		rows, err := ch.QueryRows(ctx, host, port,
			in.GetSource().GetReadUsername(), in.GetSource().GetReadPassword(), query)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", query, err)
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("%s: no rows", query)
		}
		return rows[0], nil
	}

	loaded, err := read(fmt.Sprintf("SELECT count() FROM %s.%s", database, table))
	if err != nil {
		return nil, err
	}
	// The dump is the only thing in this table, so a mismatch means rows were
	// dropped on the way in -- a schema that no longer accepts them, or a
	// retention clause sweeping timestamps that are by now in the past.
	if loaded[0] != strconv.Itoa(window.Rows) {
		return nil, fmt.Errorf("golden dump loaded %s rows, expected %d", loaded[0], window.Rows)
	}

	/*
	 * The window the ASSERTIONS run in is a narrow slice of the dump, not the
	 * whole six hours.
	 *
	 * Downstream the browser checks an exact row count and looks for a body one
	 * row carries; over 22k rows behind the explorer's default limit of 50,
	 * neither question can be answered. The time range is ours to choose, so it
	 * is chosen small enough to fit under that limit, and everything reported
	 * below is measured inside it.
	 *
	 * Screenshots use the full span instead, straight from window.json.
	 */
	bounds, err := read(fmt.Sprintf(
		"SELECT toUnixTimestamp64Milli(min(Timestamp)), toUnixTimestamp64Milli(max(Timestamp)) FROM (SELECT Timestamp FROM %s.%s ORDER BY Timestamp LIMIT %d)",
		database, table, assertWindowRows))
	if err != nil {
		return nil, err
	}
	firstMs, err := strconv.ParseInt(bounds[0], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("min timestamp %q: %w", bounds[0], err)
	}
	lastMs, err := strconv.ParseInt(bounds[1], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("max timestamp %q: %w", bounds[1], err)
	}

	/*
	 * A second of margin either side, because Timestamp is DateTime64(9) and
	 * these bounds are milliseconds: the maximum truncates DOWN, so querying
	 * exactly it would drop the row it came from.
	 *
	 * The margin is applied BEFORE counting, not after. The rows here are about
	 * a second apart, so a second either side pulls in neighbours -- and a count
	 * taken over the tight window while the browser queries the padded one is
	 * how this first came out three rows short.
	 */
	fromMs := firstMs - 1000
	toMs := lastMs + 1000

	// Counted rather than assumed to be assertWindowRows: the margin admits
	// whatever falls inside it, and the count the browser sees has to be the
	// count reported here.
	where := fmt.Sprintf("WHERE Timestamp BETWEEN fromUnixTimestamp64Milli(toInt64(%d)) AND fromUnixTimestamp64Milli(toInt64(%d))", fromMs, toMs)
	windowed, err := read(fmt.Sprintf("SELECT count() FROM %s.%s %s", database, table, where))
	if err != nil {
		return nil, err
	}
	total, err := strconv.Atoi(windowed[0])
	if err != nil {
		return nil, fmt.Errorf("windowed count %q: %w", windowed[0], err)
	}
	if total > explorerDefaultLimit {
		return nil, fmt.Errorf("assertion window holds %d rows, above the explorer's default limit of %d",
			total, explorerDefaultLimit)
	}

	// Some but not all, on two independent axes -- the property the downstream
	// assertions rest on. Picked by frequency and pinned by name so a rerun on
	// the same dump asks the same question.
	severity, severityCount, err := partial(read, database, table, where, "SeverityText", total)
	if err != nil {
		return nil, err
	}
	service, serviceCount, err := partial(read, database, table, where, "ServiceName", total)
	if err != nil {
		return nil, err
	}

	// A body exactly one row carries, inside the window. The dump's bodies embed
	// a timestamp and an address, so most are unique; `ORDER BY Body` makes the
	// choice the same one every run rather than whichever the engine happened to
	// return first.
	unique, err := read(fmt.Sprintf(
		"SELECT Body, any(SeverityText) FROM %s.%s %s GROUP BY Body HAVING count() = 1 ORDER BY Body LIMIT 1",
		database, table, where))
	if err != nil {
		return nil, fmt.Errorf("no body in the window appears exactly once, so a single-row assertion is impossible: %w", err)
	}

	out := &seedlogspb.Output{
		FromMs:         fromMs,
		ToMs:           toMs,
		Total:          int32(total),
		Severity:       severity,
		SeverityCount:  int32(severityCount),
		Service:        service,
		ServiceCount:   int32(serviceCount),
		UniqueBody:     unique[0],
		UniqueSeverity: unique[1],
	}

	log.Info("golden log dump loaded",
		"loaded", window.Rows, "windowFrom", out.FromMs, "windowTo", out.ToMs,
		"total", out.Total, "severity", out.Severity, "severityCount", out.SeverityCount,
		"service", out.Service, "serviceCount", out.ServiceCount)
	return out, nil
}

// partial returns the most common value of a column together with its count,
// having checked that it covers some but not all rows.
//
// A value covering everything would make the downstream filter assertion pass
// without the filter doing anything, which is the way that check fails silently.
func partial(read func(string) ([]string, error), database, table, where, column string, total int) (string, int, error) {
	row, err := read(fmt.Sprintf(
		"SELECT %s, count() AS n FROM %s.%s %s GROUP BY %s ORDER BY n DESC, %s LIMIT 1",
		column, database, table, where, column, column))
	if err != nil {
		return "", 0, err
	}
	n, err := strconv.Atoi(row[1])
	if err != nil {
		return "", 0, fmt.Errorf("%s count %q: %w", column, row[1], err)
	}
	if n == 0 || n == total {
		return "", 0, fmt.Errorf("%s=%q covers %d of %d rows; an assertion on it would not test the filter",
			column, row[0], n, total)
	}
	return row[0], n, nil
}
