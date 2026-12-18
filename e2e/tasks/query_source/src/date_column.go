package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/dock"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

// checkDateColumn reads a source whose table is ordered by a date and then by
// the time. The rows come newest first over a midnight, and ClickHouse reads
// the end of the table, not the whole of it.
func checkDateColumn(ctx context.Context, in *querysourcepb.Input, fail func(string, ...any)) int {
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

	const total, stepMs = 400_000, 432
	database := src.GetClickhouse().GetDatabase()
	table := src.GetClickhouse().GetTable() + "_dated"
	host, port := in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort())
	exec := func(q string) error {
		_, err := ch.Exec(ctx, host, port, "default", "", q)
		return err
	}
	for _, q := range []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table),
		fmt.Sprintf("CREATE TABLE %s.%s (EventDate Date, EventTime DateTime('UTC'), Body String) "+
			"ENGINE = MergeTree PARTITION BY EventDate ORDER BY (EventDate, EventTime)", database, table),
		fmt.Sprintf("INSERT INTO %s.%s SELECT toDate(ts, 'UTC'), ts, toString(n) FROM ("+
			"SELECT number AS n, toDateTime('2020-01-01 00:00:00', 'UTC') + intDiv(number * %d, 1000) AS ts FROM numbers(%d))",
			database, table, stepMs, total),
	} {
		if err := exec(q); err != nil {
			fail("prepare the table with a date column: %v", err)
			return 0
		}
	}
	defer func() { _ = exec(fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table)) }()

	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = src.GetSlug() + "-dated"
	cp.Name = src.GetName() + " (date column)"
	spec := cp.GetClickhouse()
	spec.Table, spec.TimeColumn, spec.DateColumn = table, "EventTime", "EventDate"
	spec.SeverityColumn, spec.DefaultChosenColumns = "", []string{"Body"}
	spec.Columns = []*telescopev1.Column{
		{Name: "EventDate", Type: "Date"},
		{Name: "EventTime", Type: "DateTime('UTC')"},
		{Name: "Body", Type: "String"},
	}
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()

	read := func(from, to time.Time, pageSize int32, limit int) (map[string]int, bool) {
		seen := map[string]int{}
		last := to
		n := 0
		for row, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
			Source: created.GetSlug(), PageSize: pageSize,
			Start: from.Format(time.RFC3339Nano), End: to.Format(time.RFC3339Nano),
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("Body")}},
		}) {
			if err != nil {
				fail("QueryLogs with a date column: %v", err)
				return nil, false
			}
			if row.Time.After(last) {
				fail("QueryLogs with a date column: %s comes after %s", row.Time, last)
			}
			last = row.Time
			body, _ := row.Get("Body")
			seen[fmt.Sprint(body)]++
			if n++; n == limit {
				break
			}
		}
		return seen, true
	}

	midnight := time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC)
	from, to := midnight.Add(-5*time.Minute), midnight.Add(5*time.Minute)
	seen, ok := read(from, to, 100, 0)
	if !ok {
		return 0
	}
	want := 0
	for n := range total {
		at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(n*stepMs/1000) * time.Second)
		if at.Before(from) || !at.Before(to) {
			continue
		}
		want++
		if seen[strconv.Itoa(n)] != 1 {
			fail("QueryLogs over midnight gives the row %d %d times", n, seen[strconv.Itoa(n)])
			break
		}
	}
	if len(seen) != want {
		fail("QueryLogs over midnight gives %d rows, want %d", len(seen), want)
	}

	page, err := c.Query.Logs(ctx, &telescopev1.QueryLogsRequest{
		Source: created.GetSlug(),
		Start:  midnight.AddDate(0, 0, -1).Format(time.RFC3339Nano), End: midnight.AddDate(0, 0, 1).Format(time.RFC3339Nano),
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("Body"), Query: "Body = '0'"}},
	})
	if err != nil {
		fail("QueryLogs for the oldest row: %v", err)
	} else if len(page.GetRows()) != 1 {
		fail("QueryLogs finds the oldest row of the range %d times, want 1", len(page.GetRows()))
	}

	if _, ok := read(midnight.AddDate(0, 0, -1), midnight.AddDate(0, 0, 1), 50, 50); !ok {
		return 1
	}
	if err := exec("SYSTEM FLUSH LOGS"); err != nil {
		fail("flush the query log: %v", err)
		return 1
	}
	rows, err := ch.QueryRows(ctx, host, port, "default", "", fmt.Sprintf(
		"SELECT read_rows FROM system.query_log WHERE type = 'QueryFinish' AND query LIKE 'SELECT%%%s%%LIMIT%%' "+
			"AND query NOT LIKE '%%query_log%%' ORDER BY event_time_microseconds DESC LIMIT 1 FORMAT TabSeparated", table))
	if err != nil || len(rows) != 1 {
		fail("read the query log: %v, %v", rows, err)
		return 1
	}
	if n, err := strconv.Atoi(rows[0][0]); err != nil || n == 0 || n > total/4 {
		fail("the newest 50 rows of two days read %s of %d rows: the order does not follow the key of the table", rows[0][0], total)
	}
	if err := checkQueriesInServerLog(ctx, in.GetTelescope().GetContainerName(), table); err != nil {
		fail("datasources.clickhouse.log_queries: %v", err)
	}
	return 4
}

// checkQueriesInServerLog finds the SQL of a read of the table in the log of
// the server, and the line with its result under the same query_id.
func checkQueriesInServerLog(ctx context.Context, container, table string) error {
	stdout, _, err := dock.Logs(ctx, container)
	if err != nil {
		return err
	}
	sent, done := map[string]bool{}, 0
	for raw := range strings.SplitSeq(stdout, "\n") {
		var line struct {
			Msg     string   `json:"msg"`
			QueryID string   `json:"query_id"`
			SQL     string   `json:"sql"`
			Took    *float64 `json:"duration_ms"`
		}
		if json.Unmarshal([]byte(raw), &line) != nil {
			continue
		}
		switch line.Msg {
		case "clickhouse query sent":
			if strings.Contains(line.SQL, table) {
				sent[line.QueryID] = true
			}
		case "clickhouse query done":
			if sent[line.QueryID] && line.Took != nil {
				done++
			}
		}
	}
	if len(sent) == 0 || done != len(sent) {
		return fmt.Errorf("the log has the SQL of %d queries to %s and the result of %d", len(sent), table, done)
	}
	return nil
}
