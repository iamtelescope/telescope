package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/iamtelescope/axon/sdk"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	kindquerylogspb "github.com/iamtelescope/telescope-e2e/tasks/kind_query_logs"
)

type kindQueryLogs struct{}

type checks struct{ passed int }

func (c *checks) check(what string, pass bool, detail string, args ...any) error {
	if !pass {
		return fmt.Errorf("%s: %s", what, fmt.Sprintf(detail, args...))
	}
	sdk.Logger().Info("ok", "check", what)
	c.passed++
	return nil
}

type line struct {
	pod, container string
	n              int
}

func read(ctx context.Context, c *client.Client, source, marker string) ([]line, error) {
	return readWith(ctx, c, source, marker, "", nil)
}

func readWith(ctx context.Context, c *client.Client, source, marker, query string, contextColumns map[string]string) ([]line, error) {
	req := &telescopev1.QueryLogsRequest{
		Source: source, Start: "now-15m", End: "now", PageSize: 40,
		Spec: &telescopev1.QueryLogsRequest_Query{Query: &telescopev1.LogQuery{
			Query: query, Columns: proto.String("pod, container, body"), ContextColumns: contextColumns,
		}},
	}
	var out []line
	for row, err := range c.Query.LogsAll(ctx, req) {
		if err != nil {
			return nil, err
		}
		text := func(name string) string {
			v, _ := row.Get(name)
			if v == nil {
				return ""
			}
			return fmt.Sprint(v)
		}
		body := text("body")
		num, ok := strings.CutPrefix(strings.TrimSpace(body), marker+" ")
		if !ok {
			return nil, fmt.Errorf("a row that is not the producer's: %q", body)
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			return nil, fmt.Errorf("a line without its number: %q", body)
		}
		out = append(out, line{pod: text("pod"), container: text("container"), n: n})
	}
	return out, nil
}

func (kindQueryLogs) Execute(ctx context.Context, in *kindquerylogspb.Input) (*kindquerylogspb.Output, error) {
	tc, src, prod := in.GetTelescope(), in.GetSource(), in.GetProducer()
	if tc.GetHost() == "" || src.GetSource() == "" || prod.GetPod() == "" {
		return nil, fmt.Errorf("a dependency is missing")
	}
	c, err := tele.Dial(tc.GetHost(), tc.GetGrpcPort(), in.GetAuth().GetApiToken())
	if err != nil {
		return nil, err
	}
	defer c.Close()
	r := &checks{}

	first, err := read(ctx, c, src.GetSource(), prod.GetMarker())
	if err != nil {
		return nil, err
	}
	if err := r.check("the source returns the producer's lines", len(first) >= 3, "got %d rows", len(first)); err != nil {
		return nil, err
	}
	wrong := slices.IndexFunc(first, func(l line) bool { return l.pod != prod.GetPod() || l.container != "writer" })
	if err := r.check("every row is the producer pod's writer container", wrong < 0, "row %d: %+v", wrong, first[max(wrong, 0)]); err != nil {
		return nil, err
	}
	nums := make([]int, len(first))
	for i, l := range first {
		nums[i] = l.n
	}
	slices.Sort(nums)
	gap := -1
	for i := 1; i < len(nums); i++ {
		if nums[i] != nums[i-1]+1 {
			gap = i
			break
		}
	}
	if err := r.check("the numbered lines have no gaps and no repeats", gap < 0, "around %v", nums[max(gap-1, 0):min(gap+2, len(nums))]); err != nil {
		return nil, err
	}

	highest := nums[len(nums)-1]
	time.Sleep(4 * time.Second)
	later, err := read(ctx, c, src.GetSource(), prod.GetMarker())
	if err != nil {
		return nil, err
	}
	newest := slices.MaxFunc(later, func(a, b line) int { return a.n - b.n }).n
	if err := r.check("a later read has newer lines: the logs are live", newest > highest, "newest %d, before %d", newest, highest); err != nil {
		return nil, err
	}

	if err := narrowing(ctx, c, r, src.GetSource(), prod.GetPod(), prod.GetLabelSelector(), prod.GetMarker()); err != nil {
		return nil, err
	}

	sdk.Logger().Info("kubernetes logs checked", "checks", r.passed, "highest", newest)
	return &kindquerylogspb.Output{ChecksPassed: int32(r.passed), HighestLine: int32(newest)}, nil
}

// What a query and the context columns do to the set of containers that is
// read: a condition on a container column narrows it, a label is readable, and
// a scope or a regular expression that cannot work is refused.
func narrowing(ctx context.Context, c *client.Client, r *checks, source, pod, selector, marker string) error {
	byLabel, err := readWith(ctx, c, source, marker, "labels.app='"+pod+"'", nil)
	if err != nil {
		return err
	}
	if err := r.check("a query on a label finds the rows of the pod", len(byLabel) >= 3, "got %d rows", len(byLabel)); err != nil {
		return err
	}
	none, err := readWith(ctx, c, source, marker, "container='no-such-container'", nil)
	if err := r.check("a query that matches no container is an empty answer, not an error", err == nil && len(none) == 0, "got %d rows, error %v", len(none), err); err != nil {
		return err
	}

	noSeverity, err := readWith(ctx, c, source, marker, "severity=null", nil)
	if err := r.check("a row of a source without severity rules has no severity: null finds it", err == nil && len(noSeverity) >= 3, "got %d rows, error %v", len(noSeverity), err); err != nil {
		return err
	}
	emptySeverity, err := readWith(ctx, c, source, marker, "severity=''", nil)
	if err := r.check("and an empty string does not", err == nil && len(emptySeverity) == 0, "got %d rows, error %v", len(emptySeverity), err); err != nil {
		return err
	}

	_, err = readWith(ctx, c, source, marker, "", map[string]string{"scope": "not-a-path"})
	if err := r.check("a scope that is not a path is refused",
		status.Code(err) == codes.InvalidArgument && strings.Contains(fmt.Sprint(err), "is not a path"), "got %v", err); err != nil {
		return err
	}
	_, err = readWith(ctx, c, source, marker, "body ~ '([unclosed'", nil)
	if err := r.check("a regular expression that does not compile is refused",
		status.Code(err) == codes.InvalidArgument && strings.Contains(fmt.Sprint(err), "regular expression"), "got %v", err); err != nil {
		return err
	}

	tree, err := c.Query.KubernetesScope(ctx, &telescopev1.QueryKubernetesScopeRequest{
		Source: source, Level: telescopev1.KubernetesScopeLevel_KUBERNETES_SCOPE_LEVEL_NAMESPACE, Filter: "labels.app = '" + pod + "'",
	})
	if err := r.check("the scope of the source has the namespace of the producer",
		err == nil && len(tree.GetEntries()) == 1 && tree.GetEntries()[0].GetPodCount() == 1 && tree.GetEntries()[0].GetContainerCount() == 2,
		"got %v, error %v", tree, err); err != nil {
		return err
	}
	byPath, err := readWith(ctx, c, source, marker, "container='writer'", map[string]string{"scope": tree.GetEntries()[0].GetPath()})
	if err := r.check("the path of an entry works as the scope of a read", err == nil && len(byPath) >= 3, "got %d rows, error %v", len(byPath), err); err != nil {
		return err
	}
	_, err = c.Query.KubernetesScope(ctx, &telescopev1.QueryKubernetesScopeRequest{Source: source, Filter: "no_such_column = 1"})
	if err := r.check("a filter with an unknown column is refused", status.Code(err) == codes.InvalidArgument, "got %v", err); err != nil {
		return err
	}

	const oneStream = "kind-one-stream"
	if _, err := c.Sources.Create(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: oneStream, Name: "kind one stream", Connection: connectionOf(ctx, c, source),
		ExecuteQueryOnOpen: proto.Bool(false),
		Config: &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{
			PodLabelSelector: selector, MaxStreams: 1,
		}},
	}}); err != nil {
		return fmt.Errorf("create source: %w", err)
	}
	deadline := time.Now().Add(3 * time.Minute)
	var narrowed []line
	for {
		narrowed, err = readWith(ctx, c, oneStream, marker, "container='writer'", nil)
		if err == nil && len(narrowed) > 0 {
			break
		}
		if code := status.Code(err); code == codes.PermissionDenied || code == codes.NotFound || code == codes.Unauthenticated {
			return fmt.Errorf("the query is refused, waiting will not help: %w", err)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the source with a limit of one stream returned nothing within 3m (last error: %v)", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if err := r.check("a condition on the container in the query brings the scope under the stream limit", len(narrowed) >= 3, "got %d rows", len(narrowed)); err != nil {
		return err
	}
	_, err = readWith(ctx, c, oneStream, marker, "", nil)
	if err := r.check("without the condition the two containers are above the limit of one stream",
		err != nil && strings.Contains(fmt.Sprint(err), "resolves to 2 streams"), "got %v", err); err != nil {
		return err
	}
	_, err = readWith(ctx, c, oneStream, marker, "container='writer' or body~'x'", nil)
	return r.check("a condition that a row can pass without it does not narrow the scope",
		err != nil && strings.Contains(fmt.Sprint(err), "resolves to 2 streams"), "got %v", err)
}

func connectionOf(ctx context.Context, c *client.Client, source string) string {
	got, err := c.Sources.Get(ctx, &telescopev1.GetSourceRequest{Slug: source})
	if err != nil {
		return ""
	}
	return got.GetConnection()
}

func main() {
	sdk.RunProto[*kindquerylogspb.Input, *kindquerylogspb.Output](kindQueryLogs{})
}
