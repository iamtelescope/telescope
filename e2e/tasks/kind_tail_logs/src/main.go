package main

import (
	"context"
	"fmt"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	kindtaillogspb "github.com/iamtelescope/telescope-e2e/tasks/kind_tail_logs"
)

const wait = 45 * time.Second

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

func lines(rows []tele.TailRow, pod, marker string) ([]int, error) {
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		if row.Text("pod") != pod || row.Text("container") != "writer" {
			return nil, fmt.Errorf("a row of %s/%s", row.Text("pod"), row.Text("container"))
		}
		n, ok := row.Number("body", marker)
		if !ok {
			return nil, fmt.Errorf("a line without its number: %q", row.Text("body"))
		}
		out = append(out, n)
	}
	return out, nil
}

type kindTailLogs struct{}

func (kindTailLogs) Execute(ctx context.Context, in *kindtaillogspb.Input) (*kindtaillogspb.Output, error) {
	tc, src, prod := in.GetTelescope(), in.GetSource(), in.GetProducer()
	if tc.GetHost() == "" || src.GetSource() == "" || prod.GetPod() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	k := &checks{}

	req := &telescopev1.TailLogsRequest{
		Source: src.GetSource(), Start: "now-5s",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: "container='writer'", Columns: proto.String("pod, container, body"),
		}},
	}
	t := tele.OpenTail(ctx, c, req)
	defer t.Close()
	first, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 8 })
	if err != nil {
		return nil, fmt.Errorf("the first stream: %w (gaps %v)", err, t.Gaps)
	}
	nums, err := lines(first, prod.GetPod(), prod.GetMarker())
	if err != nil {
		return nil, fmt.Errorf("the first stream: %w", err)
	}
	if err := k.check("the producer's lines come live, in order, with no number missing and no gap",
		tele.Consecutive(nums) < 0 && len(t.Gaps) == 0, "lines %v, gaps %v", nums, t.Gaps); err != nil {
		return nil, err
	}
	if err := k.check("the columns come in the first rows message and in no other", t.FirstHasCols && t.ColumnMessages == 1,
		"first has columns %v, %d of %d rows messages had them", t.FirstHasCols, t.ColumnMessages, t.RowsMessages); err != nil {
		return nil, err
	}
	last, token := nums[len(nums)-1], t.Token
	t.Close()

	time.Sleep(3 * time.Second)
	resumed := proto.Clone(req).(*telescopev1.TailLogsRequest)
	resumed.ResumeToken = token
	t2 := tele.OpenTail(ctx, c, resumed)
	defer t2.Close()
	second, err := t2.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 5 })
	if err != nil {
		return nil, fmt.Errorf("the resumed stream: %w (gaps %v)", err, t2.Gaps)
	}
	next, err := lines(second, prod.GetPod(), prod.GetMarker())
	if err != nil {
		return nil, fmt.Errorf("the resumed stream: %w", err)
	}
	if err := k.check("a stream opened again with the resume token goes on from the next line: none lost, none twice",
		next[0] == last+1 && tele.Consecutive(next) < 0 && len(t2.Gaps) == 0,
		"last line before %d, then %v, gaps %v", last, next, t2.Gaps); err != nil {
		return nil, err
	}

	sdk.Logger().Info("kubernetes tail checked", "checks", k.passed)
	return &kindtaillogspb.Output{ChecksPassed: int32(k.passed)}, nil
}

func main() {
	sdk.RunProto[*kindtaillogspb.Input, *kindtaillogspb.Output](kindTailLogs{})
}
