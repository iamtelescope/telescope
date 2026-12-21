package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	taildockerpb "github.com/iamtelescope/telescope-e2e/tasks/tail_docker"
)

const (
	connectionSlug = "e2e-docker-proxy"
	sourceSlug     = "e2e-docker-tail"
	wait           = 30 * time.Second
	enough         = 15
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

// lines are the numbers of the writer's lines, in the order they came; an
// error for a row of another container or a line without its number.
func lines(rows []tele.TailRow, container, marker string) ([]int, error) {
	out := make([]int, 0, len(rows))
	for _, row := range rows {
		if got := strings.TrimPrefix(row.Text("container_name"), "/"); got != container {
			return nil, fmt.Errorf("a row of container %q", got)
		}
		n, ok := row.Number("body", marker)
		if !ok {
			return nil, fmt.Errorf("a line without its number: %q", row.Text("body"))
		}
		out = append(out, n)
	}
	return out, nil
}

func around(nums []int, i int) []int {
	return nums[max(i-2, 0):min(i+2, len(nums))]
}

type tailDocker struct{}

func (tailDocker) Execute(ctx context.Context, in *taildockerpb.Input) (*taildockerpb.Output, error) {
	tc, proxy, writer := in.GetTelescope(), in.GetProxy(), in.GetWriter()
	if tc.GetHost() == "" || proxy.GetAddress() == "" || writer.GetContainerName() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	cleanup := context.WithoutCancel(ctx)

	if _, err := c.Connections.Create(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connectionSlug, Name: connectionSlug, Description: "The Docker daemon through a read-only socket proxy",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: proxy.GetAddress()}},
	}}); err != nil {
		return nil, fmt.Errorf("create connection: %w", err)
	}
	defer func() {
		_ = c.Connections.Delete(cleanup, &telescopev1.DeleteConnectionRequest{Slug: connectionSlug})
	}()
	if _, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: sourceSlug, Name: "Docker tail", Connection: connectionSlug, ExecuteQueryOnOpen: proto.Bool(false),
		Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{}},
	}}); err != nil {
		return nil, fmt.Errorf("create source: %w", err)
	}
	defer func() {
		_ = c.Sources.Delete(cleanup, &telescopev1.DeleteSourceRequest{Slug: sourceSlug})
	}()

	k := &checks{}
	name, marker := writer.GetContainerName(), writer.GetMarker()
	req := &telescopev1.TailLogsRequest{
		Source: sourceSlug, Start: "now-5s",
		Spec: &telescopev1.TailLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: "stream='stdout'", Columns: proto.String("container_name, body"),
			ContextColumns: map[string]string{"container": name},
		}},
	}
	t := tele.OpenTail(ctx, c, req)
	defer t.Close()
	first, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= enough })
	if err != nil {
		return nil, fmt.Errorf("the first stream: %w (gaps %v)", err, t.Gaps)
	}
	nums, err := lines(first, name, marker)
	if err != nil {
		return nil, fmt.Errorf("the first stream: %w", err)
	}
	if i := tele.Consecutive(nums); i >= 0 {
		return nil, fmt.Errorf("the writer's lines in order with no number missing: around %v", around(nums, i))
	}
	k.passed++
	sdk.Logger().Info("ok", "check", "the writer's lines come in order with no number missing", "from", nums[0], "to", nums[len(nums)-1])
	if err := k.check("the stream reports no gap", len(t.Gaps) == 0, "gaps %v", t.Gaps); err != nil {
		return nil, err
	}
	if err := k.check("the columns come in the first rows message and in no other", t.FirstHasCols && t.ColumnMessages == 1,
		"first has columns %v, %d of %d rows messages had them", t.FirstHasCols, t.ColumnMessages, t.RowsMessages); err != nil {
		return nil, err
	}
	last, token := nums[len(nums)-1], t.Token
	t.Close()

	// The writer goes on while no stream is open.
	time.Sleep(2 * time.Second)
	resumed := proto.Clone(req).(*telescopev1.TailLogsRequest)
	resumed.ResumeToken = token
	t2 := tele.OpenTail(ctx, c, resumed)
	defer t2.Close()
	second, err := t2.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= enough })
	if err != nil {
		return nil, fmt.Errorf("the resumed stream: %w (gaps %v)", err, t2.Gaps)
	}
	next, err := lines(second, name, marker)
	if err != nil {
		return nil, fmt.Errorf("the resumed stream: %w", err)
	}
	if err := k.check("a stream opened again with the resume token goes on from the next line: none lost, none twice",
		next[0] == last+1 && tele.Consecutive(next) < 0 && len(t2.Gaps) == 0,
		"last line before %d, then %v, gaps %v", last, next[:min(len(next), 8)], t2.Gaps); err != nil {
		return nil, err
	}
	n := len(first) + len(second)
	sdk.Logger().Info("docker tail checked", "checks", k.passed, "lines", n)
	return &taildockerpb.Output{ChecksPassed: int32(k.passed), LinesStreamed: int32(n)}, nil
}

func main() {
	sdk.RunProto[*taildockerpb.Input, *taildockerpb.Output](tailDocker{})
}
