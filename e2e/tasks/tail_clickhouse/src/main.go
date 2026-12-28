package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/ch"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	tailclickhousepb "github.com/iamtelescope/telescope-e2e/tasks/tail_clickhouse"
)

const (
	marker  = "tail-e2e line"
	service = "tail"
	columns = "Timestamp, Body, ServiceName"
	wait    = 20 * time.Second
)

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

type tailClickHouse struct{}

type run struct {
	ctx   context.Context
	in    *tailclickhousepb.Input
	table string
	next  int
}

// write puts n numbered rows of the service, each followed by a row of
// another service that the query must keep out, at the current time or
// shifted by offset. The times rise with the numbers.
func (r *run) write(n int, offset time.Duration) error {
	base := time.Now().UTC().Add(offset)
	values := make([]string, 0, 2*n)
	for i := range n {
		ts := base.Add(time.Duration(i) * time.Millisecond)
		values = append(values,
			fmt.Sprintf("(fromUnixTimestamp64Nano(toInt64(%d)), '%s', 'INFO', 9, '%s %d')", ts.UnixNano(), service, marker, r.next),
			fmt.Sprintf("(fromUnixTimestamp64Nano(toInt64(%d)), '%s-other', 'INFO', 9, '%s %d')", ts.Add(500*time.Microsecond).UnixNano(), service, marker, r.next),
		)
		r.next++
	}
	q := fmt.Sprintf("INSERT INTO %s (Timestamp, ServiceName, SeverityText, SeverityNumber, Body) VALUES %s", r.table, strings.Join(values, ", "))
	t := r.in.GetTable()
	_, err := ch.Exec(r.ctx, r.in.GetClickhouse().GetHost(), int(r.in.GetClickhouse().GetHttpPort()), t.GetWriteUsername(), t.GetWritePassword(), q)
	return err
}

// numbers are the numbers of the rows, or an error for a row that is not one
// of the service's.
func numbers(rows []tele.TailRow) ([]int, error) {
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		n, ok := row.Number("Body", marker)
		if !ok || row.Text("ServiceName") != service {
			return nil, fmt.Errorf("a row the query should have kept out: %v", row.Values)
		}
		out = append(out, n)
	}
	return out, nil
}

func span(from, to int) []int {
	out := make([]int, 0, to-from)
	for n := from; n < to; n++ {
		out = append(out, n)
	}
	return out
}

func oldestFirst(rows []tele.TailRow) bool {
	return slices.IsSortedFunc(rows, func(a, b tele.TailRow) int { return a.Time.Compare(b.Time) })
}

func (tailClickHouse) Execute(ctx context.Context, in *tailclickhousepb.Input) (*tailclickhousepb.Output, error) {
	tc, chc, tbl := in.GetTelescope(), in.GetClickhouse(), in.GetTable()
	if tc.GetHost() == "" || chc.GetHost() == "" || tbl.GetDatabase() == "" || in.GetSource().GetSlug() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	log := sdk.Logger()

	r := &run{ctx: ctx, in: in, table: tbl.GetDatabase() + ".tail_e2e"}
	admin := func(q string) error {
		_, err := ch.Exec(ctx, chc.GetHost(), int(chc.GetHttpPort()), "default", "", q)
		return err
	}
	if err := admin("DROP TABLE IF EXISTS " + r.table); err != nil {
		return nil, err
	}
	if err := admin(fmt.Sprintf("CREATE TABLE %s AS %s.%s", r.table, tbl.GetDatabase(), tbl.GetTable())); err != nil {
		return nil, fmt.Errorf("create %s: %w", r.table, err)
	}
	defer func() { _ = admin("DROP TABLE IF EXISTS " + r.table) }()

	slug, err := copySource(ctx, c, in.GetSource().GetSlug())
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: slug})
	}()

	k := &checks{}
	req := &telescopev1.TailLogsRequest{
		Source: slug, Start: "now-1m",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: "ServiceName='" + service + "'", Columns: proto.String(columns),
		}},
	}

	// Rows written before the stream opens, inside its start.
	if err := r.write(3, -5*time.Second); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	t := tele.OpenTail(ctx, c, req)
	defer t.Close()
	before, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 3 })
	if err != nil {
		return nil, fmt.Errorf("rows written before the stream: %w", err)
	}
	nums, err := numbers(before)
	if err := k.check("a stream that starts in the past sends the rows written before it, oldest first",
		err == nil && slices.Equal(nums, span(0, 3)) && oldestFirst(before), "got %v (%v)", nums, err); err != nil {
		return nil, err
	}

	if err := r.write(4, 0); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	live, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 4 })
	if err != nil {
		return nil, fmt.Errorf("rows written while the stream is open: %w", err)
	}
	nums, err = numbers(live)
	if err := k.check("rows written while the stream is open arrive, oldest first, and the query keeps out the other service",
		err == nil && slices.Equal(nums, span(3, 7)) && oldestFirst(live), "got %v (%v)", nums, err); err != nil {
		return nil, err
	}

	// A row with a time before the last one sent, as a collector that writes
	// its batch later than another one.
	late := r.next
	if err := r.write(1, -3*time.Second); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	overdue, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 1 })
	if err != nil {
		return nil, fmt.Errorf("a row written late: %w", err)
	}
	nums, err = numbers(overdue)
	if err := k.check("a row written late, with a time before the last one sent, arrives",
		err == nil && slices.Equal(nums, span(late, late+1)) && overdue[0].Time.Before(live[len(live)-1].Time), "got %v (%v)", nums, err); err != nil {
		return nil, err
	}

	// Nothing more is written: heartbeats, and no row again.
	quiet, err := t.Quiet(5 * time.Second)
	if err := k.check("a quiet stream sends heartbeats and no row twice",
		err == nil && len(quiet) == 0 && t.Heartbeats > 0, "rows %v, heartbeats %d, error %v", quiet, t.Heartbeats, err); err != nil {
		return nil, err
	}
	names := make([]string, len(t.Columns))
	for i, col := range t.Columns {
		names[i] = col.GetName()
	}
	if err := k.check("the columns come in the first rows message and in no other",
		t.FirstHasCols && t.ColumnMessages == 1 && slices.Equal(names, []string{"Timestamp", "Body", "ServiceName"}),
		"first has columns %v, %d of %d rows messages had them, columns %v", t.FirstHasCols, t.ColumnMessages, t.RowsMessages, names); err != nil {
		return nil, err
	}
	if err := k.check("every message carries a resume token", t.Token != "", "no token"); err != nil {
		return nil, err
	}
	token := t.Token
	t.Close()

	// Written while no stream is open: the resumed stream must send exactly these.
	first := r.next
	if err := r.write(5, 0); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	resumed := proto.Clone(req).(*telescopev1.TailLogsRequest)
	resumed.ResumeToken = token
	t2 := tele.OpenTail(ctx, c, resumed)
	defer t2.Close()
	after, err := t2.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 5 })
	if err != nil {
		return nil, fmt.Errorf("the resumed stream: %w", err)
	}
	more, qerr := t2.Quiet(3 * time.Second)
	after = append(after, more...)
	nums, err = numbers(after)
	if err := k.check("a stream opened again with the resume token sends the rows written in between: none lost, none twice",
		err == nil && qerr == nil && slices.Equal(nums, span(first, first+5)) && oldestFirst(after), "got %v (%v, %v)", nums, err, qerr); err != nil {
		return nil, err
	}
	if err := k.check("the resumed stream has its own columns, once", t2.FirstHasCols && t2.ColumnMessages == 1,
		"first has columns %v, %d messages had them", t2.FirstHasCols, t2.ColumnMessages); err != nil {
		return nil, err
	}
	t2.Close()

	raw := tele.OpenTail(ctx, c, &telescopev1.TailLogsRequest{
		Source: slug, Start: "now-1m",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{RawQuery: "1 = 1"}},
	})
	err = raw.Refusal(wait)
	raw.Close()
	if err := k.check("a raw query is INVALID_ARGUMENT", status.Code(err) == codes.InvalidArgument, "got %v", err); err != nil {
		return nil, err
	}

	other := proto.Clone(req).(*telescopev1.TailLogsRequest)
	other.GetQuery().Query = "ServiceName='" + service + "-other'"
	other.ResumeToken = token
	foreign := tele.OpenTail(ctx, c, other)
	err = foreign.Refusal(wait)
	foreign.Close()
	if err := k.check("a resume token of another request is INVALID_ARGUMENT",
		status.Code(err) == codes.InvalidArgument && strings.Contains(fmt.Sprint(err), "resume_token"), "got %v", err); err != nil {
		return nil, err
	}

	streamed := len(before) + len(live) + len(overdue) + len(after)
	log.Info("clickhouse tail checked", "checks", k.passed, "rows", streamed)
	return &tailclickhousepb.Output{ChecksPassed: int32(k.passed), RowsStreamed: int32(streamed)}, nil
}

// copySource makes a copy of the seeded source over the task's own table.
func copySource(ctx context.Context, c *client.Client, slug string) (string, error) {
	src, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: slug})
	if err != nil {
		return "", fmt.Errorf("GetSource %s: %w", slug, err)
	}
	cp := proto.Clone(src).(*telescopev1.Source)
	cp.Slug = slug + "-tail"
	cp.Name = src.GetName() + " (tail)"
	if cp.GetClickhouse() == nil {
		return "", fmt.Errorf("source %s is not a ClickHouse source", slug)
	}
	cp.GetClickhouse().Table = "tail_e2e"
	created, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: cp})
	if err != nil {
		return "", fmt.Errorf("CreateSource %s: %w", cp.Slug, err)
	}
	return created.GetSlug(), nil
}

func main() {
	sdk.RunProto[*tailclickhousepb.Input, *tailclickhousepb.Output](tailClickHouse{})
}
