package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	querysourcepb "github.com/iamtelescope/telescope-e2e/tasks/query_source"
)

// checkJSONColumn reads a column of the ClickHouse type JSON. The object, a
// path in it and the names of its keys must come out of every interface.
func checkJSONColumn(ctx context.Context, in *querysourcepb.Input, base string, sess *tele.Session, fail func(string, ...any)) int {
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
	database, table := src.GetClickhouse().GetDatabase(), src.GetClickhouse().GetTable()+"_json"
	exec := func(q string) error {
		_, err := ch.Exec(ctx, in.GetClickhouse().GetHost(), int(in.GetClickhouse().GetHttpPort()), "default", "", q)
		return err
	}
	defer func() { _ = exec(fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table)) }()
	for _, q := range []string{
		fmt.Sprintf("DROP TABLE IF EXISTS %s.%s", database, table),
		fmt.Sprintf("CREATE TABLE %s.%s (Time DateTime64(3), Attrs JSON, Labels Map(String, String), Objects Map(String, JSON)) ENGINE = MergeTree ORDER BY Time", database, table),
		fmt.Sprintf(`INSERT INTO %s.%s SELECT now64(3), '{"http":{"method":"GET","status":500},"tags":["a","b"]}', map('status', '500', 'size', '90'), map('a', '{"x":{"y":1}}'::JSON)`, database, table),
		fmt.Sprintf(`INSERT INTO %s.%s SELECT now64(3), '{"http":{"method":"PUT","status":200},"user":"ann"}', map('status', 'n/a', 'size', '1000'), map()`, database, table),
	} {
		if err := exec(q); err != nil {
			fail("prepare the table with a JSON column: %v", err)
			return 0
		}
	}

	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = src.GetSlug() + "-json"
	cp.Name = src.GetName() + " (JSON column)"
	spec := cp.GetClickhouse()
	spec.Table, spec.TimeColumn, spec.DateColumn = table, "Time", ""
	spec.SeverityColumn, spec.DefaultChosenColumns = "", []string{"Attrs"}
	spec.Columns = []*telescopev1.Column{
		{Name: "Time", Type: "DateTime64(3)"},
		{Name: "Attrs", Type: "JSON"},
		{Name: "Labels", Type: "Map(String, String)"},
		{Name: "Objects", Type: "Map(String, JSON)"},
	}
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		fail("CreateSource %s: %v", cp.Slug, err)
		return 0
	}
	slug := created.GetSlug()
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: slug})
	}()

	const filter = "Attrs.http.status >= 500"
	const object = `{"http":{"method":"GET","status":500},"tags":["a","b"]}`
	const objects = `{"a":{"x":{"y":1}}}`
	now := time.Now()
	from, to := now.Add(-time.Hour), now.Add(time.Hour)

	rows := 0
	for row, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source: slug, Start: from.Format(time.RFC3339Nano), End: to.Format(time.RFC3339Nano),
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Columns: proto.String("Attrs, Attrs.http.status as status, Objects"), Query: filter,
		}},
	}) {
		if err != nil {
			fail("QueryLogs over a JSON column: %v", err)
			break
		}
		rows++
		attrs, _ := row.Get("Attrs")
		status, _ := row.Get("status")
		if raw, _ := json.Marshal(attrs); string(raw) != object || fmt.Sprint(status) != "500" {
			fail("QueryLogs over a JSON column gives %s and the status %v, want %s and 500", raw, status, object)
		}
		inMap, _ := row.Get("Objects")
		if raw, _ := json.Marshal(inMap); string(raw) != objects {
			fail("QueryLogs over a Map(String, JSON) column gives %s, want %s", raw, objects)
		}
	}
	if rows != 1 {
		fail("QueryLogs %q gives %d rows, want 1", filter, rows)
	}

	stream := tele.OpenTail(ctx, c, &telescopev1.TailLogsRequest{
		Source: slug, Start: "now-1h",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{Columns: proto.String("Objects")}},
	})
	if _, err := stream.Until(30*time.Second, func(rows []tele.TailRow) bool { return len(rows) >= 2 }); err != nil {
		fail("a live stream over a Map(String, JSON) column: %v", err)
	}
	stream.Close()

	post := func(path string, body map[string]any, out any) bool {
		body["from"], body["to"] = from.UnixMilli(), to.UnixMilli()
		status, raw, err := sess.PostJSON(ctx, "/ui/v1/sources/"+slug+path, body)
		if err != nil || status != 200 {
			fail("POST %s over a JSON column: HTTP %d, %v: %.300s", path, status, err, raw)
			return false
		}
		if err := json.Unmarshal(raw, out); err != nil {
			fail("decode %s over a JSON column: %v", path, err)
			return false
		}
		return true
	}
	var data dataEnvelope
	if post("/data", map[string]any{"columns": "Attrs", "query": filter, "limit": 10, "context_columns": map[string]any{}}, &data) {
		if !data.Result || len(data.Data.Rows) != 1 {
			fail("/data over a JSON column gives %d rows, errors %v", len(data.Data.Rows), data.Errors)
		} else {
			values, _ := data.Data.Rows[0]["data"].(map[string]any)
			if raw, _ := json.Marshal(values["Attrs"]); string(raw) != object {
				fail("/data over a JSON column gives %s, want %s", raw, object)
			}
		}
	}

	// Numbers in the text of a Map: 90 is less than 100 only as a number, and
	// "n/a" is no number and stops nothing.
	for _, q := range []struct{ query, method string }{
		{"Labels.status|int >= 500", "GET"},
		{"Labels.size|int > 100", "PUT"},
		{"Labels.size|float < 100.5", "GET"},
		{"Labels.status|int = null", "PUT"},
	} {
		var env dataEnvelope
		if !post("/data", map[string]any{"columns": "Labels.size|int as size", "query": q.query, "limit": 10, "context_columns": map[string]any{}}, &env) {
			continue
		}
		if !env.Result || len(env.Data.Rows) != 1 {
			fail("%q gives %d rows, want 1; errors %v", q.query, len(env.Data.Rows), env.Errors)
			continue
		}
		raw, _ := json.Marshal(env.Data.Rows[0]["data"])
		if !strings.Contains(string(raw), `"method":"`+q.method+`"`) {
			fail("%q gives the row %s, want the one with %s", q.query, raw, q.method)
		}
	}

	for _, k := range []struct {
		segments []string
		want     string
	}{
		{[]string{"Attrs"}, "http:json tags:array user:string"},
		{[]string{"Attrs", "http"}, "method:string status:int"},
	} {
		var env struct {
			Result bool `json:"result"`
			Data   struct {
				Keys []struct {
					Name string `json:"name"`
					Type string `json:"type"`
				} `json:"keys"`
			} `json:"data"`
			Errors []string `json:"errors"`
		}
		if !post("/json-keys", map[string]any{"column": "Attrs", "segments": k.segments}, &env) {
			continue
		}
		var got []string
		for _, key := range env.Data.Keys {
			got = append(got, key.Name+":"+key.Type)
		}
		if !env.Result || strings.Join(got, " ") != k.want {
			fail("the keys under %v are %v, want %s; errors %v", k.segments, got, k.want, env.Errors)
		}
	}

	answer, err := tele.MCP(ctx, base, tele.MCPCall{
		Token: in.GetAuth().GetApiToken(), Method: "tools/call", Tool: "query_logs",
		Arguments: map[string]any{"source": slug, "columns": "Attrs", "query": filter, "start": "now-1h"},
	})
	if err != nil {
		fail("query_logs over a JSON column: %v", err)
		return 5
	}
	if text, isError, err := answer.ToolText(); err != nil || isError || !strings.Contains(text, object) {
		fail("query_logs over a JSON column gives %.500s, %v; want %s in it", text, err, object)
	}
	return 5
}
