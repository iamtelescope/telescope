package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/dock"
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

func runningFirst(states []string) bool {
	other := false
	for _, s := range states {
		if s != "running" {
			other = true
		} else if other {
			return false
		}
	}
	return len(states) > 0 && states[0] == "running"
}

// longLines reads a container whose every line is one JSON object of more than
// two of the 16 KB pieces Docker cuts a line into. A row has to hold the whole
// object: a filter on its last key finds nothing in a piece. With a terminal
// Docker sends the pieces in another form.
func longLines(ctx context.Context, c *client.Client, k *checks, tty bool) error {
	const pad = 40_000
	name, what := "telescope-e2e-long-lines", "a container"
	if tty {
		name, what = name+"-tty", "a container with a terminal"
	}
	if dock.ContainerExists(ctx, name) {
		if err := dock.ContainerRemove(ctx, name); err != nil {
			return err
		}
	}
	script := fmt.Sprintf(`pad=$(head -c %d /dev/zero | tr '\0' x); while true; do printf '{"pad":"%%s","end":"yes"}\n' "$pad"; sleep 0.5; done`, pad)
	if _, err := dock.Run(ctx, dock.RunOpts{Image: "busybox:1.36", Name: name, TTY: tty, Cmd: []string{"sh", "-c", script}}); err != nil {
		return err
	}
	defer func() { _ = dock.ContainerRemove(context.WithoutCancel(ctx), name) }()

	whole := func(body string) error {
		if got := strings.Count(body, "x"); got != pad || len(body) > pad+100 {
			return fmt.Errorf("%d of %d characters in a body of %d", got, pad, len(body))
		}
		return nil
	}
	spec := &telescopev1.LogQuery{
		Query: "body.end = 'yes'", Columns: proto.String("container_name, body"),
		ContextColumns: map[string]string{"container": name},
	}
	t := tele.OpenTail(ctx, c, &telescopev1.TailLogsRequest{
		Source: sourceSlug, Start: "now-5s", Spec: &telescopev1.TailLogsRequest_Query{Query: spec},
	})
	defer t.Close()
	rows, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= 3 })
	if err != nil {
		return fmt.Errorf("the stream of long lines of %s: %w (gaps %v)", what, err, t.Gaps)
	}
	for _, row := range rows {
		if err := whole(row.Text("body")); err != nil {
			return fmt.Errorf("a long line in the stream of %s: %w", what, err)
		}
	}
	k.passed++

	found := 0
	for row, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source: sourceSlug, Start: "now-1m", End: "now", Spec: &telescopev1.QueryLogsRequest_Query{Query: spec},
	}) {
		if err != nil {
			return fmt.Errorf("query the long lines of %s: %w", what, err)
		}
		body, _ := row.Get("body")
		if err := whole(fmt.Sprint(body)); err != nil {
			return fmt.Errorf("a long line in a query of %s: %w", what, err)
		}
		found++
	}
	return k.check("a line longer than 16 KB is one row in a query and in a stream of "+what, found >= 3, "the query found %d rows", found)
}

// loadMore reads the writer's lines the way the explorer does: a first page
// with its graph, then the next, older ones. Docker sends the whole window on
// every read, so the numbers show that each page starts where the last ended.
func loadMore(ctx context.Context, base string, k *checks, container, marker string) error {
	const size, pages = 5, 3
	sess, err := tele.Login(ctx, base, "telescope", "telescope")
	if err != nil {
		return err
	}
	now := time.Now()
	body := map[string]any{
		"from": now.Add(-time.Minute).UnixMilli(), "to": now.UnixMilli(), "limit": size, "group_by": "",
		"columns": "body", "query": "stream='stdout'", "context_columns": map[string]any{"container": []string{container}},
	}
	path := "/ui/v1/sources/" + sourceSlug + "/data-and-graph"
	var nums []int
	for page := range pages {
		status, raw, err := sess.PostJSON(ctx, path, body)
		if err != nil || status != 200 {
			return fmt.Errorf("POST %s: HTTP %d, %v: %.300s", path, status, err, raw)
		}
		var env struct {
			Result     bool     `json:"result"`
			Errors     []string `json:"errors"`
			Validation struct {
				Result bool              `json:"result"`
				Fields map[string]string `json:"fields"`
			} `json:"validation"`
			Data struct {
				Rows []struct {
					Data map[string]any `json:"data"`
				} `json:"rows"`
				NextPageToken string `json:"next_page_token"`
			} `json:"data"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if !env.Result || !env.Validation.Result {
			return fmt.Errorf("POST %s: %v %v", path, env.Errors, env.Validation.Fields)
		}
		if len(env.Data.Rows) < size || env.Data.NextPageToken == "" {
			return fmt.Errorf("page %d has %d rows and the token %q", page+1, len(env.Data.Rows), env.Data.NextPageToken)
		}
		for _, row := range env.Data.Rows {
			n, ok := tele.TailRow{Values: row.Data}.Number("body", marker)
			if !ok {
				return fmt.Errorf("a line without its number: %v", row.Data["body"])
			}
			nums = append(nums, n)
		}
		path = "/ui/v1/sources/" + sourceSlug + "/data/next"
		body["page_token"], body["page_size"] = env.Data.NextPageToken, size
	}
	oldestFirst := slices.Clone(nums)
	slices.Reverse(oldestFirst)
	return k.check("the explorer loads older lines page by page: none lost, none twice",
		tele.Consecutive(oldestFirst) < 0, "newest first: %v", nums)
}

// rowFilter reads the writer through a source whose row filter keeps the even
// lines: a query and a live stream give no other, whatever the query asks for.
func rowFilter(ctx context.Context, c *client.Client, k *checks, container, marker string) error {
	slug := sourceSlug + "-even"
	if _, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: slug, Name: "Docker even lines", Connection: connectionSlug, ExecuteQueryOnOpen: proto.Bool(false),
		Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{RowFilter: "body ~ '[02468]$'"}},
	}}); err != nil {
		return fmt.Errorf("create source: %w", err)
	}
	defer func() {
		_ = c.Sources.Delete(context.WithoutCancel(ctx), &telescopev1.DeleteSourceRequest{Slug: slug})
	}()
	spec := &telescopev1.LogQuery{
		Query: "stream = 'stdout' or body ~ '[13579]$'", Columns: proto.String("container_name, body"),
		ContextColumns: map[string]string{"container": container},
	}
	odd := func(nums []int) bool { return slices.ContainsFunc(nums, func(n int) bool { return n%2 != 0 }) }

	var read []tele.TailRow
	for row, err := range c.Query.LogsAll(ctx, &telescopev1.QueryLogsRequest{
		Source: slug, Start: "now-1m", End: "now", Spec: &telescopev1.QueryLogsRequest_Query{Query: spec},
	}) {
		if err != nil {
			return fmt.Errorf("query: %w", err)
		}
		name, _ := row.Get("container_name")
		body, _ := row.Get("body")
		read = append(read, tele.TailRow{Values: map[string]any{"container_name": name, "body": body}})
	}
	nums, err := lines(read, container, marker)
	if err != nil {
		return err
	}
	if err := k.check("a query gives only the rows of the row filter", len(nums) >= 3 && !odd(nums), "got %v", nums); err != nil {
		return err
	}

	t := tele.OpenTail(ctx, c, &telescopev1.TailLogsRequest{Source: slug, Start: "now-5s", Spec: &telescopev1.TailLogsRequest_Query{Query: spec}})
	defer t.Close()
	rows, err := t.Until(wait, func(rows []tele.TailRow) bool { return len(rows) >= enough })
	if err != nil {
		return fmt.Errorf("the stream: %w (gaps %v)", err, t.Gaps)
	}
	if nums, err = lines(rows, container, marker); err != nil {
		return err
	}
	return k.check("a live stream gives only the rows of the row filter", !odd(nums), "got %v", nums)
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
	var states []string
	for container, err := range c.Query.DockerContainersAll(ctx, &telescopev1.QueryDockerContainersRequest{Source: sourceSlug}) {
		if err != nil {
			return nil, fmt.Errorf("list containers: %w", err)
		}
		states = append(states, container.GetState())
	}
	if err := k.check("the running containers come first", runningFirst(states), "states %v", states); err != nil {
		return nil, err
	}
	status, err := c.Sources.Status(ctx, &telescopev1.GetSourceStatusRequest{Slug: sourceSlug})
	if err != nil {
		return nil, fmt.Errorf("source status: %w", err)
	}
	for _, b := range status.GetBlocks() {
		if err := k.check("the status block "+b.GetKey()+" is read through the proxy", b.GetError() == "", "%s", b.GetError()); err != nil {
			return nil, err
		}
	}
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
	t2.Close()
	for _, tty := range []bool{false, true} {
		if err := longLines(ctx, c, k, tty); err != nil {
			return nil, err
		}
	}
	if err := loadMore(ctx, fmt.Sprintf("http://%s:%d", tc.GetHost(), tc.GetPort()), k, name, marker); err != nil {
		return nil, fmt.Errorf("load more: %w", err)
	}
	if err := rowFilter(ctx, c, k, name, marker); err != nil {
		return nil, fmt.Errorf("row filter: %w", err)
	}
	n := len(first) + len(second)
	sdk.Logger().Info("docker tail checked", "checks", k.passed, "lines", n)
	return &taildockerpb.Output{ChecksPassed: int32(k.passed), LinesStreamed: int32(n)}, nil
}

func main() {
	sdk.RunProto[*taildockerpb.Input, *taildockerpb.Output](tailDocker{})
}
