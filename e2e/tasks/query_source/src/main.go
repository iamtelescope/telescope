package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

// The columns every query asks for, so a row can be checked field by field
// rather than only counted.
const columns = "Timestamp,Body,SeverityText,ServiceName"

/*
Pulls a source column out of a row.

A row is not flat -- marshalRow in the clickhouse datasource returns
{time, severity, data{...}}, with the source's columns under `data` and the
severity column promoted to the top. Reading a column off the row itself yields
nil, which is what the first version of this check did.
*/
func column(row map[string]any, name string) string {
	data, ok := row["data"].(map[string]any)
	if !ok {
		return ""
	}
	v, ok := data[name]
	if !ok || v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

type dataEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Rows []map[string]any `json:"rows"`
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

type querySource struct{}

func (querySource) Execute(ctx context.Context, in *querysourcepb.Input) (*querysourcepb.Output, error) {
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
	slug := in.GetSource().GetSlug()
	if slug == "" {
		return nil, fmt.Errorf("source dependency missing (no slug)")
	}
	seed := in.GetSeed()
	if seed.GetTotal() == 0 {
		return nil, fmt.Errorf("seed dependency missing (no rows)")
	}

	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())
	log := sdk.Logger()

	sess, err := tele.Login(ctx, base, username, password)
	if err != nil {
		return nil, err
	}

	var failures []string
	fail := func(format string, args ...any) {
		msg := fmt.Sprintf(format, args...)
		log.Error("check failed", "detail", msg)
		failures = append(failures, msg)
	}

	dataPath := "/ui/v1/sources/" + slug + "/data"
	query := func(flyql string, limit int) ([]map[string]any, error) {
		body := map[string]any{
			"from": seed.GetFromMs(), "to": seed.GetToMs(),
			"columns": columns, "query": flyql, "limit": limit,
			"context_columns": map[string]any{},
		}
		status, raw, err := sess.PostJSON(ctx, dataPath, body)
		if err != nil {
			return nil, fmt.Errorf("POST %s (%q): %w", dataPath, flyql, err)
		}
		if status != 200 {
			return nil, fmt.Errorf("POST %s (%q): HTTP %d: %.300s", dataPath, flyql, status, raw)
		}
		var env dataEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, fmt.Errorf("decode %s (%q): %w", dataPath, flyql, err)
		}
		if !env.Result {
			return nil, fmt.Errorf("query %q failed: %s", flyql, strings.Join(env.Errors, ", "))
		}
		return env.Data.Rows, nil
	}

	// A limit above the fixture size: a limit that happened to equal the
	// expected count would make an over-fetching bug look correct.
	const limit = 100

	checks := 0
	matched := 0
	var uiRows []map[string]any

	// 1. Everything in the window. Proves the rows arrived, the source's time
	//    column is wired up, and the window bounds them.
	if rows, err := query("", limit); err != nil {
		fail("%v", err)
	} else {
		checks++
		matched = len(rows)
		uiRows = rows
		if len(rows) != int(seed.GetTotal()) {
			fail("unfiltered window returned %d rows, want %d", len(rows), seed.GetTotal())
		}
	}

	// 2 and 3. Two filters over different axes: a count that is right for one
	//    and wrong for the other rules out a filter being ignored entirely.
	for _, c := range []struct {
		flyql string
		want  int32
	}{
		{fmt.Sprintf("SeverityText='%s'", seed.GetSeverity()), seed.GetSeverityCount()},
		{fmt.Sprintf("ServiceName='%s'", seed.GetService()), seed.GetServiceCount()},
	} {
		rows, err := query(c.flyql, limit)
		if err != nil {
			fail("%v", err)
			continue
		}
		checks++
		if len(rows) != int(c.want) {
			fail("query %q returned %d rows, want %d", c.flyql, len(rows), c.want)
		}
	}

	// 4. Down to one KNOWN row -- the check that a filter selects the right row
	//    rather than merely fewer of them.
	unique := fmt.Sprintf("Body='%s'", seed.GetUniqueBody())
	if rows, err := query(unique, limit); err != nil {
		fail("%v", err)
	} else {
		checks++
		switch {
		case len(rows) != 1:
			fail("query %q returned %d rows, want exactly 1", unique, len(rows))
		default:
			if got := column(rows[0], "Body"); got != seed.GetUniqueBody() {
				fail("query %q matched a row whose Body is %q, want %q", unique, got, seed.GetUniqueBody())
			}
			if got := column(rows[0], "ServiceName"); got == "" {
				fail("query %q returned a row with no ServiceName under data", unique)
			}
			// The promoted severity comes from the source's severity_column
			// mapping, not from the raw row, so it can be wrong on its own.
			if got := fmt.Sprint(rows[0]["severity"]); got != seed.GetUniqueSeverity() {
				fail("query %q returned severity %q, want %q -- the source's severity column mapping is off",
					unique, got, seed.GetUniqueSeverity())
			}
		}
	}

	// 5. The histogram counts the same rows the table does. It is a separate
	//    query path in the datasource, so it can disagree.
	graphPath := "/ui/v1/sources/" + slug + "/graph-data"
	graphBody := map[string]any{
		"from": seed.GetFromMs(), "to": seed.GetToMs(),
		"query": "", "group_by": "", "context_columns": map[string]any{},
	}
	if status, raw, err := sess.PostJSON(ctx, graphPath, graphBody); err != nil {
		fail("POST %s: %v", graphPath, err)
	} else if status != 200 {
		fail("POST %s: HTTP %d: %.300s", graphPath, status, raw)
	} else {
		var env graphEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			fail("decode %s: %v", graphPath, err)
		} else if !env.Result {
			fail("graph-data failed: %s", strings.Join(env.Errors, ", "))
		} else {
			checks++
			if env.Data.Total != int64(seed.GetTotal()) {
				fail("graph-data total is %d, want %d -- the histogram and the table disagree",
					env.Data.Total, seed.GetTotal())
			}
		}
	}

	checks += checkUIFacets(ctx, in, sess, fail)
	checks += checkClientGone(ctx, in, sess, dataPath, fail)
	checks += checkReadBudget(ctx, in, sess, fail)
	checks += checkTwoDatabases(ctx, in, sess, fail)
	checks += checkStatus(ctx, in, sess, dataPath, fail)
	checks += checkTimeUnit(ctx, in, fail)
	checks += checkJSONColumn(ctx, in, base, sess, fail)

	grpcChecks, err := checkGRPC(ctx, in, uiRows, fail)
	if err != nil {
		return nil, err
	}
	checks += grpcChecks

	if len(failures) > 0 {
		return nil, fmt.Errorf("%d check(s) failed:\n  %s", len(failures), strings.Join(failures, "\n  "))
	}

	log.Info("seeded rows read back through telescope", "checks", checks, "rows", matched, "source", slug)
	return &querysourcepb.Output{ChecksPassed: int32(checks), RowsMatched: int32(matched)}, nil
}

// checkClientGone drops a slow read after two seconds and asks ClickHouse if
// the query still runs. The raw query holds a scalar subquery over a table
// that never ends, so without a stop it runs to the timeout of the source
// (60s). The marker is a string in the query, which is how system.processes
// finds it.
func checkClientGone(ctx context.Context, in *querysourcepb.Input, sess *tele.Session, dataPath string, fail func(string, ...any)) int {
	seed := in.GetSeed()
	marker := fmt.Sprintf("e2e-client-gone-%d", time.Now().UnixNano())
	running := func() (int, error) {
		out, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "",
			"SELECT count() FROM system.processes WHERE query LIKE '%"+marker+"%' AND query NOT LIKE '%system.processes%'")
		if err != nil {
			return 0, err
		}
		return strconv.Atoi(strings.TrimSpace(out))
	}

	reqCtx, drop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		_, _, err := sess.PostJSON(reqCtx, dataPath, map[string]any{
			"from": seed.GetFromMs(), "to": seed.GetToMs(),
			"columns": columns, "query": "", "limit": 1,
			"raw_query":       "(SELECT count() FROM numbers(1000000000000) WHERE sipHash64(number) % 7 = 3) >= 0 AND '" + marker + "' != ''",
			"context_columns": map[string]any{},
		})
		done <- err
	}()

	started := false
	for range 40 {
		time.Sleep(100 * time.Millisecond)
		n, err := running()
		if err != nil {
			drop()
			fail("ask ClickHouse what runs: %v", err)
			return 0
		}
		if n == 1 {
			started = true
			break
		}
	}
	if !started {
		drop()
		fail("the slow query did not start in ClickHouse in 4s (%v)", <-done)
		return 0
	}

	drop()
	<-done
	for range 50 {
		time.Sleep(100 * time.Millisecond)
		n, err := running()
		if err != nil {
			fail("ask ClickHouse what runs: %v", err)
			return 0
		}
		if n == 0 {
			return 1
		}
	}
	fail("the query still runs in ClickHouse 5s after its caller left: the limit on queries at one time does not see it")
	return 1
}

// checkReadBudget reads rows that are far larger than a log line: 100 rows of
// 400 KB, 40 MB in all, in a table of their own so that no other task sees
// them. Telescope reads rows from ClickHouse one at a time and stops at a
// budget of bytes, so:
//   - /ui/v1 gives back fewer rows than there are and says that the answer
//     was cut by its size (the budget is 32 MB);
//   - QueryLogs gives back every row, each one time, over its pages: a read
//     that stopped at the budget is a full page with a next one, not a loss.
func checkReadBudget(ctx context.Context, in *querysourcepb.Input, sess *tele.Session, fail func(string, ...any)) int {
	const (
		fatRows  = 100
		fatBytes = 400_000
	)
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		fail("dial gRPC: %v", err)
		return 0
	}
	defer c.Close()

	slug := in.GetSource().GetSlug()
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		fail("GetSource %s: %v", slug, err)
		return 0
	}
	database, table := src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable()
	fat := table + "_fat"
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	for _, q := range []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, fat),
		fmt.Sprintf("CREATE TABLE %s.%s AS %s.%s", database, fat, database, table),
		fmt.Sprintf("INSERT INTO %s.%s (Timestamp, SeverityText, ServiceName, Body) "+
			"SELECT toDateTime64('2020-01-01 00:00:00', 9, 'UTC') + number, 'INFO', 'fat', "+
			"concat(toString(number), '-', repeat('x', %d)) FROM numbers(%d) SETTINGS max_block_size = 10",
			database, fat, fatBytes, fatRows),
	} {
		if err := exec(q); err != nil {
			fail("prepare the table of large rows: %v", err)
			return 0
		}
	}
	defer func() { _ = exec(fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, fat)) }()

	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = slug + "-fat"
	cp.Name = src.GetName() + " (large rows)"
	cp.GetClickhouse().Table = fat
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()

	from := time.Date(2019, 12, 31, 23, 0, 0, 0, time.UTC)
	to := time.Date(2020, 1, 1, 1, 0, 0, 0, time.UTC)

	path := "/ui/v1/sources/" + created.GetSlug() + "/data"
	status, raw, err := sess.PostJSON(ctx, path, map[string]any{
		"from": from.UnixMilli(), "to": to.UnixMilli(),
		"columns": columns, "query": "", "limit": 1000,
		"context_columns": map[string]any{},
	})
	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Rows    []json.RawMessage `json:"rows"`
			Message *string           `json:"message"`
		} `json:"data"`
		Errors []string `json:"errors"`
	}
	switch {
	case err != nil:
		fail("POST %s: %v", path, err)
	case status != 200:
		fail("POST %s: HTTP %d: %.300s", path, status, raw)
	case json.Unmarshal(raw, &env) != nil || !env.Result:
		fail("read of large rows failed: %.300s", raw)
	case len(env.Data.Rows) == 0 || len(env.Data.Rows) >= fatRows:
		fail("/ui/v1 returned %d of %d large rows: the budget of bytes did not cut the read", len(env.Data.Rows), fatRows)
	case len(raw) > 40<<20:
		fail("/ui/v1 answered with %d bytes, over the budget", len(raw))
	case env.Data.Message == nil || !strings.Contains(*env.Data.Message, "size limit"):
		fail("/ui/v1 cut the answer to %d rows and did not say so", len(env.Data.Rows))
	}

	seen := map[string]int{}
	for row, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source: created.GetSlug(),
		Start:  from.Format(time.RFC3339Nano), End: to.Format(time.RFC3339Nano),
		PageSize: 1000,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns: proto.String(columns),
		}},
	}) {
		if err != nil {
			fail("QueryLogs over large rows: %v", err)
			return 1
		}
		body, _ := row.Get("Body")
		id, _, _ := strings.Cut(fmt.Sprint(body), "-")
		seen[id]++
	}
	if len(seen) != fatRows {
		fail("QueryLogs returned %d different large rows over its pages, want %d", len(seen), fatRows)
	}
	for id, n := range seen {
		if n != 1 {
			fail("QueryLogs returned large row %s %d times", id, n)
		}
	}
	return 1
}

// checkTwoDatabases reads two sources of one connection that are in different
// databases. The two share one pool of connections, and a pool has no
// database of its own: each query names its database itself. So each source
// must read its own table, and the current database of its query must be the
// database of the source (a raw query asks currentDatabase()).
func checkTwoDatabases(ctx context.Context, in *querysourcepb.Input, sess *tele.Session, fail func(string, ...any)) int {
	const otherRows = 3
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		fail("dial gRPC: %v", err)
		return 0
	}
	defer c.Close()

	slug := in.GetSource().GetSlug()
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		fail("GetSource %s: %v", slug, err)
		return 0
	}
	conn, err := c.Connections.Get(ctx, &telescopev1.GetConnectionRequest{Slug: src.GetConnection()})
	if err != nil {
		fail("GetConnection %s: %v", src.GetConnection(), err)
		return 0
	}
	database, table := src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable()
	other := database + "_other"
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	for _, q := range []string{
		fmt.Sprintf("DROP DATABASE IF EXISTS %s", other),
		fmt.Sprintf("CREATE DATABASE %s", other),
		fmt.Sprintf("CREATE TABLE %s.%s AS %s.%s", other, table, database, table),
		fmt.Sprintf("INSERT INTO %s.%s (Timestamp, SeverityText, ServiceName, Body) "+
			"SELECT toDateTime64('2020-01-01 00:00:00', 9, 'UTC') + number, 'INFO', 'other', "+
			"concat('other-', toString(number)) FROM numbers(%d)", other, table, otherRows),
		fmt.Sprintf("GRANT SELECT ON %s.* TO '%s'", other, conn.GetClickhouse().GetUser()),
	} {
		if err := exec(q); err != nil {
			fail("prepare the second database: %v", err)
			return 0
		}
	}
	defer func() { _ = exec(fmt.Sprintf("DROP DATABASE IF EXISTS %s", other)) }()

	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = slug + "-other"
	cp.Name = src.GetName() + " (second database)"
	cp.GetClickhouse().Database = other
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()

	// The rows of a source whose current database is `current`. The raw query
	// is false in any other database, so a query that ran in the wrong one
	// returns nothing.
	read := func(source, current string, fromMs, toMs int64) ([]map[string]any, error) {
		path := "/ui/v1/sources/" + source + "/data"
		status, raw, err := sess.PostJSON(ctx, path, map[string]any{
			"from": fromMs, "to": toMs,
			"columns": columns, "query": "", "limit": 10,
			"raw_query":       "currentDatabase() = '" + current + "'",
			"context_columns": map[string]any{},
		})
		var env dataEnvelope
		switch {
		case err != nil:
			return nil, err
		case status != 200:
			return nil, fmt.Errorf("HTTP %d: %.300s", status, raw)
		case json.Unmarshal(raw, &env) != nil || !env.Result:
			return nil, fmt.Errorf("%.300s", raw)
		}
		return env.Data.Rows, nil
	}
	seed := in.GetSeed()
	rows, err := read(slug, database, seed.GetFromMs(), seed.GetToMs())
	if err != nil {
		fail("read %s in its own database: %v", slug, err)
		return 0
	}
	if len(rows) == 0 {
		fail("%s returned no rows with currentDatabase() = %q: its query ran in another database", slug, database)
	}

	from := time.Date(2019, 12, 31, 23, 0, 0, 0, time.UTC).UnixMilli()
	to := time.Date(2020, 1, 1, 1, 0, 0, 0, time.UTC).UnixMilli()
	rows, err = read(created.GetSlug(), other, from, to)
	if err != nil {
		fail("read %s in the second database: %v", created.GetSlug(), err)
		return 1
	}
	if len(rows) != otherRows {
		fail("%s returned %d rows with currentDatabase() = %q, want %d", created.GetSlug(), len(rows), other, otherRows)
	}
	for _, row := range rows {
		if body := column(row, "Body"); !strings.HasPrefix(body, "other-") {
			fail("%s returned the row %q, which is not a row of the second database", created.GetSlug(), body)
			break
		}
	}
	return 2
}

type statusEnvelope struct {
	Result bool `json:"result"`
	Data   struct {
		Kind    string `json:"kind"`
		Replica string `json:"replica"`
		Pool    *struct {
			Open    bool `json:"open"`
			MaxOpen int  `json:"max_open"`
		} `json:"pool"`
		RunningQueries int `json:"running_queries"`
		Blocks         []struct {
			Key   string `json:"key"`
			Error string `json:"error"`
			Items []struct {
				Label string `json:"label"`
				Value string `json:"value"`
				Note  string `json:"note"`
				Warn  bool   `json:"warn"`
			} `json:"items"`
			Charts []struct {
				Key        string  `json:"key"`
				Timestamps []int64 `json:"timestamps"`
				Series     []struct {
					Name string     `json:"name"`
					Data []*float64 `json:"data"`
				} `json:"series"`
			} `json:"charts"`
		} `json:"blocks"`
	} `json:"data"`
	Errors []string `json:"errors"`
}

// checkStatus reads the Status of the source and of its connection while a
// slow query runs, so that there is something to see:
//   - Telescope counts the query (running_queries) and the pool of this
//     replica is open;
//   - ClickHouse itself gives its version, the limits of the account and the
//     table of the source, with the time column found in the sorting key;
//   - the account of the suite may not read system.processes, so that block
//     says so and the others still come; with the grant it counts the query;
//   - after a flush of the logs the history of the last hour (system.query_log) has the
//     reads of this task in four charts of 60 minutes;
//   - the connection has the same blocks without the table.
func checkStatus(ctx context.Context, in *querysourcepb.Input, sess *tele.Session, dataPath string, fail func(string, ...any)) int {
	seed := in.GetSeed()
	slug := in.GetSource().GetSlug()
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		fail("dial gRPC: %v", err)
		return 0
	}
	defer c.Close()
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		fail("GetSource %s: %v", slug, err)
		return 0
	}
	conn, err := c.Connections.Get(ctx, &telescopev1.GetConnectionRequest{Slug: src.GetConnection()})
	if err != nil {
		fail("GetConnection %s: %v", src.GetConnection(), err)
		return 0
	}
	account := conn.GetClickhouse().GetUser()
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	read := func(path string) (statusEnvelope, bool) {
		var env statusEnvelope
		status, raw, err := sess.GetJSON(ctx, path)
		switch {
		case err != nil:
			fail("GET %s: %v", path, err)
		case status != 200:
			fail("GET %s: HTTP %d: %.300s", path, status, raw)
		case json.Unmarshal(raw, &env) != nil || !env.Result:
			fail("GET %s failed: %.300s", path, raw)
		default:
			return env, true
		}
		return env, false
	}
	block := func(env statusEnvelope, path, key string) (int, bool) {
		for i, b := range env.Data.Blocks {
			if b.Key == key {
				return i, true
			}
		}
		fail("GET %s has no block %q", path, key)
		return 0, false
	}

	reqCtx, drop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = sess.PostJSON(reqCtx, dataPath, map[string]any{
			"from": seed.GetFromMs(), "to": seed.GetToMs(),
			"columns": columns, "query": "", "limit": 1,
			"raw_query":       "(SELECT count() FROM numbers(1000000000000) WHERE sipHash64(number) % 7 = 3) >= 0",
			"context_columns": map[string]any{},
		})
	}()
	defer func() {
		drop()
		<-done
	}()
	time.Sleep(time.Second)

	sourcePath := "/ui/v1/sources/" + slug + "/status"
	env, ok := read(sourcePath)
	if !ok {
		return 0
	}
	checks := 1
	if env.Data.Kind != "clickhouse" || env.Data.Replica == "" {
		fail("GET %s: kind %q, replica %q", sourcePath, env.Data.Kind, env.Data.Replica)
	}
	if env.Data.RunningQueries < 1 {
		fail("GET %s counts %d running queries while one runs", sourcePath, env.Data.RunningQueries)
	}
	if env.Data.Pool == nil || !env.Data.Pool.Open || env.Data.Pool.MaxOpen < 1 {
		fail("GET %s: the pool of a connection with a running query is not open: %+v", sourcePath, env.Data.Pool)
	}
	if i, ok := block(env, sourcePath, "server"); ok {
		b := env.Data.Blocks[i]
		if b.Error != "" || len(b.Items) == 0 || b.Items[0].Label != "Version" || b.Items[0].Value == "" {
			fail("GET %s: the server block has no version: %+v", sourcePath, b)
		}
	}
	if i, ok := block(env, sourcePath, "limits"); ok {
		if b := env.Data.Blocks[i]; b.Error != "" || len(b.Items) == 0 {
			fail("GET %s: the limits block is empty: %+v", sourcePath, b)
		}
	}
	if i, ok := block(env, sourcePath, "table"); ok {
		b := env.Data.Blocks[i]
		timeColumn := false
		for _, item := range b.Items {
			if item.Label == "Time column" {
				timeColumn = !item.Warn && strings.Contains(item.Note, "sorting key")
			}
		}
		if b.Error != "" || !timeColumn {
			fail("GET %s: the table block does not find the time column in the sorting key: %+v", sourcePath, b)
		}
	}
	if i, ok := block(env, sourcePath, "running"); ok {
		if b := env.Data.Blocks[i]; !strings.Contains(b.Error, "system.processes") {
			fail("GET %s: an account that may not read system.processes must be told so: %+v", sourcePath, b)
		}
	}

	// The history is what ClickHouse wrote to its query log, and it writes
	// the log every few seconds: flush it, so the reads of this task are there.
	// The account of the suite has SELECT on system.query_log from the start.
	if err := exec("SYSTEM FLUSH LOGS"); err != nil {
		fail("flush logs: %v", err)
		return checks
	}
	system := []string{"system.processes"}
	for _, t := range system {
		if err := exec(fmt.Sprintf("GRANT SELECT ON %s TO '%s'", t, account)); err != nil {
			fail("grant %s: %v", t, err)
			return checks
		}
	}
	defer func() {
		for _, t := range system {
			_ = exec(fmt.Sprintf("REVOKE SELECT ON %s FROM '%s'", t, account))
		}
	}()
	if env, ok = read(sourcePath); ok {
		checks++
		if i, ok := block(env, sourcePath, "history"); ok {
			b := env.Data.Blocks[i]
			queries := 0.0
			if len(b.Charts) > 0 && len(b.Charts[0].Series) > 0 {
				for _, v := range b.Charts[0].Series[0].Data {
					if v != nil {
						queries += *v
					}
				}
			}
			if b.Error != "" || queries == 0 || len(b.Charts) != 4 {
				fail("GET %s: the history of the last hour has no queries or no charts: error %q, queries %v, %d charts",
					sourcePath, b.Error, queries, len(b.Charts))
			}
			for _, c := range b.Charts {
				if len(c.Timestamps) != 60 || len(c.Series) == 0 || len(c.Series[0].Data) != 60 {
					fail("GET %s: the chart %s is not 60 minutes long", sourcePath, c.Key)
				}
			}
		}
		if i, ok := block(env, sourcePath, "running"); ok {
			b := env.Data.Blocks[i]
			if b.Error != "" || len(b.Items) != 1 || b.Items[0].Value == "0" {
				fail("GET %s: with the grant the running query is not counted: %+v", sourcePath, b)
			}
		}
	}

	connPath := "/ui/v1/connections/" + src.GetConnection() + "/status"
	if env, ok = read(connPath); ok {
		checks++
		if env.Data.RunningQueries < 1 {
			fail("GET %s counts %d running queries while one runs", connPath, env.Data.RunningQueries)
		}
		for _, b := range env.Data.Blocks {
			if b.Key == "table" {
				fail("GET %s has a table block: a connection has no table", connPath)
			}
		}
		block(env, connPath, "server")
	}
	return checks
}

func main() {
	sdk.RunProto[*querysourcepb.Input, *querysourcepb.Output](querySource{})
}

// rowKey is what makes two reads of a row comparable: its time in
// milliseconds and the columns that tell rows apart. Counted as a multiset, so
// a row read twice or lost shows up even when the totals happen to match.
func rowKey(ms int64, body, severity, service string) string {
	return fmt.Sprintf("%d|%s|%s|%s", ms, body, severity, service)
}

func uiKey(row map[string]any) string {
	var ms int64
	if t, ok := row["time"].(map[string]any); ok {
		if v, ok := t["unixtime"].(float64); ok {
			ms = int64(v)
		}
	}
	return rowKey(ms, column(row, "Body"), column(row, "SeverityText"), column(row, "ServiceName"))
}

func checkGRPC(ctx context.Context, in *querysourcepb.Input, uiRows []map[string]any, fail func(string, ...any)) (int, error) {
	token := in.GetAuth().GetApiToken()
	if token == "" {
		return 0, fmt.Errorf("prepare_telescope dependency missing (no API token)")
	}
	c, err := tele.Dial(in.GetTelescope().GetHost(), in.GetTelescope().GetGrpcPort(), token)
	if err != nil {
		return 0, err
	}
	defer c.Close()

	seed := in.GetSeed()
	slug := in.GetSource().GetSlug()
	start := time.UnixMilli(seed.GetFromMs()).UTC().Format(time.RFC3339Nano)
	end := time.UnixMilli(seed.GetToMs()).UTC().Format(time.RFC3339Nano)
	checks := 0

	read := func(flyql string) (map[string]int, int, error) {
		req := &telescopev1.QueryLogsRequest{
			Source: slug, Start: start, End: end,
			// Smaller than the window, so the rows come over several pages and
			// a seam that loses or repeats a row would show.
			PageSize: 7,
			Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
				Columns: proto.String(columns), Query: flyql,
			}},
		}
		keys := map[string]int{}
		n := 0
		for row, err := range c.Query.LogsAll(ctx, req) {
			if err != nil {
				return nil, 0, fmt.Errorf("QueryLogs %q: %w", flyql, err)
			}
			text := func(name string) string {
				v, _ := row.Get(name)
				if v == nil {
					return ""
				}
				return fmt.Sprint(v)
			}
			keys[rowKey(row.Time.UnixMilli(), text("Body"), text("SeverityText"), text("ServiceName"))]++
			n++
		}
		return keys, n, nil
	}

	// 6. Every row of the window over gRPC, page by page, is the set /ui/v1
	//    returned in one go.
	if keys, n, err := read(""); err != nil {
		fail("%v", err)
	} else {
		checks++
		want := map[string]int{}
		for _, r := range uiRows {
			want[uiKey(r)]++
		}
		if n != int(seed.GetTotal()) {
			fail("QueryLogs returned %d rows over its pages, want %d", n, seed.GetTotal())
		}
		for k, count := range want {
			if keys[k] != count {
				fail("row %q: QueryLogs has it %d times, /ui/v1 %d", k, keys[k], count)
			}
		}
		for k, count := range keys {
			if _, ok := want[k]; !ok {
				fail("row %q: QueryLogs has it %d times, /ui/v1 never", k, count)
			}
		}
	}

	// 7 and 8. The two filters give the fixture's counts.
	for _, f := range []struct {
		flyql string
		want  int32
	}{
		{fmt.Sprintf("SeverityText='%s'", seed.GetSeverity()), seed.GetSeverityCount()},
		{fmt.Sprintf("ServiceName='%s'", seed.GetService()), seed.GetServiceCount()},
	} {
		_, n, err := read(f.flyql)
		if err != nil {
			fail("%v", err)
			continue
		}
		checks++
		if n != int(f.want) {
			fail("QueryLogs %q returned %d rows, want %d", f.flyql, n, f.want)
		}
	}

	either := fmt.Sprintf("SeverityText='%s' or ServiceName='%s'", seed.GetSeverity(), seed.GetService())
	least := max(seed.GetSeverityCount(), seed.GetServiceCount())
	if _, n, err := read(either); err != nil {
		fail("%v", err)
	} else {
		checks++
		if n > int(seed.GetTotal()) || n < int(least) {
			fail("QueryLogs %q returned %d rows; the window holds %d, at least %d match", either, n, seed.GetTotal(), least)
		}
	}
	rawReq := &telescopev1.QueryLogsRequest{
		Source: slug, Start: start, End: end, PageSize: 7,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns:  proto.String(columns),
			RawQuery: fmt.Sprintf("SeverityText = '%s' OR ServiceName = '%s'", seed.GetSeverity(), seed.GetService()),
		}},
	}
	rawRows := 0
	for _, err := range c.Query.LogsAll(ctx, rawReq) {
		if err != nil {
			fail("QueryLogs raw OR: %v", err)
			break
		}
		rawRows++
	}
	checks++
	if rawRows > int(seed.GetTotal()) || rawRows < int(least) {
		fail("a raw OR returned %d rows; the window holds %d, at least %d match", rawRows, seed.GetTotal(), least)
	}
	orHist, err := c.Query.Histogram(ctx, &telescopev1.QueryHistogramRequest{
		Source: slug, Start: start, End: end,
		Spec: &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{Query: either}},
	})
	if err != nil {
		fail("QueryHistogram %q: %v", either, err)
	} else {
		checks++
		if orHist.GetTotal() > int64(seed.GetTotal()) || orHist.GetTotal() < int64(least) {
			fail("QueryHistogram %q counts %d; the window holds %d, at least %d match", either, orHist.GetTotal(), seed.GetTotal(), least)
		}
	}

	// 9. The histogram counts the same rows, split by severity as the fixture
	//    says, every interval present.
	hist, err := c.Query.Histogram(ctx, &telescopev1.QueryHistogramRequest{
		Source: slug, Start: start, End: end,
		Spec:        &telescopev1.QueryHistogramRequest_Query{Query: &telescopev1.HistogramQuery{}},
		GroupColumn: proto.String("SeverityText"),
	})
	if err != nil {
		fail("QueryHistogram: %v", err)
		return checks, nil
	}
	checks++
	if hist.GetTotal() != int64(seed.GetTotal()) {
		fail("QueryHistogram total is %d, want %d", hist.GetTotal(), seed.GetTotal())
	}
	var severityRows, all int64
	for _, s := range hist.GetSeries() {
		if len(s.GetCounts()) != len(hist.GetBucketTimes()) {
			fail("series %v has %d counts for %d intervals", s.GetGroup(), len(s.GetCounts()), len(hist.GetBucketTimes()))
		}
		var sum int64
		for _, n := range s.GetCounts() {
			sum += n
		}
		all += sum
		if s.GetGroup().GetStringValue() == seed.GetSeverity() {
			severityRows = sum
		}
	}
	if all != hist.GetTotal() {
		fail("QueryHistogram series add up to %d, total says %d", all, hist.GetTotal())
	}
	if severityRows != int64(seed.GetSeverityCount()) {
		fail("QueryHistogram series %q has %d rows, want %d", seed.GetSeverity(), severityRows, seed.GetSeverityCount())
	}

	checks += checkGRPCFacets(ctx, c, in, start, end, fail)
	checks += checkDistributed(ctx, in, start, end, fail)
	checks += checkDateColumn(ctx, in, fail)
	checks += checkLimitTimeout(ctx, c, slug, start, end, fail)
	return checks, nil
}

// checkLimitTimeout is check 10: a query cut by the source's limit timeout, on
// real ClickHouse. It runs on a copy of the source, so the 1s limit does not
// reach the other tasks reading the seeded one. `sleep(2.5)` holds every block
// for longer than the limit; the answer has to be our timeout, named, in about
// a second - whether our deadline or ClickHouse's own max_execution_time stops
// it first.
func checkLimitTimeout(ctx context.Context, c *client.Client, slug, start, end string, fail func(string, ...any)) int {
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		fail("GetSource %s: %v", slug, err)
		return 0
	}
	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = slug + "-timeout"
	cp.Name = src.GetName() + " (timeout)"
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: created.GetSlug()})
	}()

	if _, err := c.Guardrails.Update(ctx, &telescopev1.UpdateGuardrailsRequest{
		Guardrails: &telescopev1.Guardrails{
			Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: created.GetSlug()},
			Timeout:  durationpb.New(time.Second),
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
	}); err != nil {
		fail("UpdateLimits timeout=1s: %v", err)
		return 0
	}

	started := time.Now()
	_, err = c.Query.Logs(ctx, &telescopev1.QueryLogsRequest{
		Source: created.GetSlug(), Start: start, End: end,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns: proto.String(columns), RawQuery: "sleep(2.5) = 0",
		}},
	})
	took := time.Since(started)
	want := "The query ran out of time: the timeout is 1s on source " + created.GetSlug() + "."
	var e *client.Error
	switch {
	case err == nil:
		fail("a query that sleeps 2.5s came back under a 1s timeout")
	case !errors.As(err, &e) || !errors.Is(err, client.ErrDeadlineExceeded):
		fail("a query over the limit timeout: want DEADLINE_EXCEEDED, got %v", err)
	case e.Message != want:
		fail("timeout message %q, want %q", e.Message, want)
	case took > 2*time.Second:
		fail("the 1s limit timeout took %s to stop the query", took.Round(time.Millisecond))
	}
	return 1
}
