package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/sr"
	"github.com/iamtelescope/telescope-e2e/internal/tele"
	tailstarrockspb "github.com/iamtelescope/telescope-e2e/tasks/tail_starrocks"
)

const (
	table   = "logs.app"
	marker  = "tail-e2e line"
	service = "tail"
	wait    = 30 * time.Second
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

type tailStarRocks struct{}

// numbers are the numbers of the rows, sorted: rows of one second may come in
// any order. An error for a row the query should have kept out.
func numbers(rows []tele.TailRow) ([]int, error) {
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		n, ok := row.Number("message", marker)
		if !ok || row.Text("service") != service {
			return nil, fmt.Errorf("a row the query should have kept out: %v", row.Values)
		}
		out = append(out, n)
	}
	slices.Sort(out)
	return out, nil
}

func span(from, to int) []int {
	out := make([]int, 0, to-from)
	for n := from; n < to; n++ {
		out = append(out, n)
	}
	return out
}

func (tailStarRocks) Execute(ctx context.Context, in *tailstarrockspb.Input) (*tailstarrockspb.Output, error) {
	tc, container, slug := in.GetTelescope(), in.GetStarrocks().GetContainerName(), in.GetSource().GetSlug()
	if tc.GetHost() == "" || container == "" || slug == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()

	next := 0
	// n rows of the service, each with a row of another service beside it,
	// at the current time in UTC: the source reads DATETIME as UTC.
	write := func(n int, offset time.Duration) error {
		now := time.Now().UTC().Add(offset)
		values := make([]string, 0, 2*n)
		for i := range n {
			ts := now.Add(time.Duration(i) * time.Millisecond).Format("2006-01-02 15:04:05.000000")
			values = append(values,
				fmt.Sprintf("('%s', 'INFO', '%s', '%s %d')", ts, service, marker, next),
				fmt.Sprintf("('%s', 'INFO', '%s-other', '%s %d')", ts, service, marker, next))
			next++
		}
		_, err := sr.Exec(ctx, container, fmt.Sprintf("INSERT INTO %s (ts, level, service, message) VALUES %s", table, strings.Join(values, ", ")))
		return err
	}
	defer func() {
		_, _ = sr.Exec(context.WithoutCancel(ctx), container, fmt.Sprintf("DELETE FROM %s WHERE service LIKE '%s%%'", table, service))
	}()

	k := &checks{}
	req := &telescopev1.TailLogsRequest{
		Source: slug, Start: "now-1m",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: "service='" + service + "'", Columns: proto.String("ts,level,service,message"),
		}},
	}
	t := tele.OpenTail(ctx, c, req)
	defer t.Close()
	// The first message is the columns: the stream has read the table once.
	if _, err := t.Until(wait, func([]tele.TailRow) bool { return t.RowsMessages > 0 }); err != nil {
		return nil, fmt.Errorf("the stream: %w", err)
	}
	if err := write(4, 0); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	live, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 4 })
	if err != nil {
		return nil, fmt.Errorf("rows written while the stream is open: %w", err)
	}
	more, qerr := t.Quiet(3 * time.Second)
	live = append(live, more...)
	nums, err := numbers(live)
	if err := k.check("rows written while the stream is open arrive once, and the query keeps out the other service",
		err == nil && qerr == nil && slices.Equal(nums, span(0, 4)), "got %v (%v, %v)", nums, err, qerr); err != nil {
		return nil, err
	}
	if err := write(1, -3*time.Second); err != nil {
		return nil, fmt.Errorf("insert: %w", err)
	}
	late, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 1 })
	if err != nil {
		return nil, fmt.Errorf("a row written late: %w", err)
	}
	more, qerr = t.Quiet(3 * time.Second)
	late = append(late, more...)
	nums, err = numbers(late)
	if err := k.check("a row written late, with a time before the last one sent, arrives once",
		err == nil && qerr == nil && slices.Equal(nums, span(4, 5)), "got %v (%v, %v)", nums, err, qerr); err != nil {
		return nil, err
	}
	if err := k.check("a quiet stream sends heartbeats", t.Heartbeats > 0, "none in 3s"); err != nil {
		return nil, err
	}
	token := t.Token
	t.Close()

	if err := write(5, 0); err != nil {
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
	more, qerr = t2.Quiet(3 * time.Second)
	after = append(after, more...)
	nums, err = numbers(after)
	if err := k.check("a stream opened again with the resume token sends the rows written in between: none lost, none twice",
		err == nil && qerr == nil && slices.Equal(nums, span(5, 10)), "got %v (%v, %v)", nums, err, qerr); err != nil {
		return nil, err
	}

	sdk.Logger().Info("starrocks tail checked", "checks", k.passed)
	return &tailstarrockspb.Output{ChecksPassed: int32(k.passed)}, nil
}

func main() {
	sdk.RunProto[*tailstarrockspb.Input, *tailstarrockspb.Output](tailStarRocks{})
}
