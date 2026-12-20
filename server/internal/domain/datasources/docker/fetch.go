package docker

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/moby/moby/client"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/severity"
)

type dockerRow struct {
	t       time.Time
	message string
	data    map[string]any
}

func (f *fetcher) FetchData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	rows, parsedCols, failures, fieldErrs, err := f.fetchRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.ReadResult{}, fieldErrs, err
	}
	return readResult(sortAndLimit(rows, in.Limit), parsedCols, failures), nil, nil
}

func (f *fetcher) FetchGraphData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
	rows, _, failures, fieldErrs, err := f.fetchRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.Histogram{}, fieldErrs, err
	}
	return buildGraph(rows, in, failures), nil, nil
}

func (f *fetcher) FetchDataAndGraph(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	rows, parsedCols, failures, fieldErrs, err := f.fetchRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.DataAndGraph{}, fieldErrs, err
	}

	combinedIn := in
	if strings.TrimSpace(combinedIn.GroupBy) == "" {
		combinedIn.GroupBy = "severity"
	}
	graph := buildGraph(rows, combinedIn, failures)
	out := datasources.DataAndGraph{Graph: graph}
	if len(in.FacetColumns) > 0 {
		facets := countFacets(rows, in)
		out.Facets = &facets
	}
	out.Read = readResult(sortAndLimit(rows, in.Limit), parsedCols, failures)
	return out, nil, nil
}

func (f *fetcher) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	rows, _, _, fieldErrs, err := f.fetchRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.Facets{}, fieldErrs, err
	}
	return countFacets(rows, in), nil, nil
}

func countFacets(rows []dockerRow, in datasources.ReadInput) datasources.Facets {
	counter := datasources.NewFacetCounter(in.FacetColumns)
	for _, r := range rows {
		counter.Add(r.data)
	}
	return counter.Facets(in)
}

// A container whose log could not be read used to be skipped in silence, and
// the bytes of one that failed mid-read were kept as if they were all of it.
// Either way the query came back successful and short, which reads exactly
// like a window with nothing in it.
type streamFailures struct {
	attempted int
	failed    int
	first     string
}

func (s *streamFailures) record(name string, err error) {
	s.failed++
	if s.first == "" {
		s.first = fmt.Sprintf("%s: %v", name, err)
	}
}

func (s streamFailures) allFailed() bool { return s.attempted > 0 && s.failed == s.attempted }

func (s streamFailures) message() string {
	return s.neutral().Message()
}

func (s streamFailures) neutral() datasources.StreamFailures {
	return datasources.StreamFailures{Attempted: s.attempted, Failed: s.failed, FirstError: s.first}
}

func (f *fetcher) fetchRows(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) ([]dockerRow, []datasources.ParsedColumn, streamFailures, datasources.FieldErrors, error) {
	var failures streamFailures

	parsedCols, fieldErrs, err := parseColumns(in.Columns)
	if err != nil {
		return nil, nil, failures, nil, err
	}
	if fieldErrs != nil {
		return nil, nil, failures, fieldErrs, nil
	}

	var (
		root             *flyql.Node
		flyqlErrorLogged bool
	)
	if strings.TrimSpace(in.Query) != "" {
		res, perr := flyql.Parse(in.Query)
		if perr != nil {
			return nil, nil, failures, datasources.FieldErrors{"query": perr.Error()}, nil
		}
		root = res.Root
	}
	evaluator := flymatcher.NewEvaluator()
	severityRules := severity.Compile(src.SeverityRules)

	cli, err := openDockerClient(connData)
	if err != nil {
		return nil, nil, failures, nil, err
	}
	defer cli.Close()

	nameFilter := containerNameFilter(in.ContextColumns)

	listed, err := cli.ContainerList(ctx, client.ContainerListOptions{
		All: true,
	})
	if err != nil {
		return nil, nil, failures, nil, err
	}

	rows := make([]dockerRow, 0)
	since := fmt.Sprintf("%d", in.Range.FromSecondFloor())
	until := fmt.Sprintf("%d", in.Range.ToSecondCeil())

	for _, c := range listed.Items {
		if !matchesNameFilter(c.Names, nameFilter) {
			continue
		}

		failures.attempted++

		stream, err := cli.ContainerLogs(ctx, c.ID, client.ContainerLogsOptions{
			ShowStdout: true,
			ShowStderr: true,
			Since:      since,
			Until:      until,
			Timestamps: true,
		})
		if err != nil {
			failures.record(primaryName(c.Names), err)
			continue
		}
		raw, readErr := io.ReadAll(stream)
		_ = stream.Close()
		if readErr != nil {
			// Whatever arrived before the error is not this container's window,
			// so it is not kept: a truncated stream counts as a failed one.
			failures.record(primaryName(c.Names), readErr)
			continue
		}

		for _, frame := range iterLogFrames(raw) {
			p := parseLogLine(frame.line)
			if !p.OK || !in.Range.Contains(p.Time) {
				continue
			}
			row := makeRow(containerInfo{id: c.ID, names: c.Names, state: string(c.State), labels: c.Labels}, frame.stream, p, severityRules)
			if root != nil {
				match, err := evaluator.Evaluate(root, flymatcher.NewRecord(row.data))
				if err != nil {
					if !flyqlErrorLogged {
						slog.Default().LogAttrs(ctx, slog.LevelWarn,
							"docker flyql evaluator error (logging once per request)",
							slog.String("error", err.Error()))
						flyqlErrorLogged = true
					}
					continue
				}
				if !match {
					continue
				}
			}
			rows = append(rows, row)
		}
	}
	if failures.allFailed() {
		return nil, nil, failures, nil, fmt.Errorf("Failed to read logs from any of the %d matching containers: %s",
			failures.attempted, failures.first)
	}
	return rows, parsedCols, failures, nil, nil
}

type containerInfo struct {
	id     string
	names  []string
	state  string
	labels map[string]string
}

func makeRow(c containerInfo, stream string, p parsedLogLine, rules *severity.Extractor) dockerRow {
	return dockerRow{
		t:       p.Time.UTC(),
		message: p.Message,
		data: map[string]any{
			"time":               p.Time.UTC(),
			"severity":           rules.Apply(p.Message),
			"container_id":       c.id,
			"container_short_id": shortContainerID(c.id),
			"container_name":     primaryName(c.names),
			"body":               datasources.ParseJSONStringValue(p.Message),
			"status":             c.state,
			"stream":             stream,
			"labels":             datasources.StringMapValue(c.labels),
		},
	}
}

func containerNameFilter(ctxCols map[string]any) []string {
	if ctxCols == nil {
		return nil
	}
	v, ok := ctxCols["container"]
	if !ok {
		return nil
	}
	var asList []any
	switch x := v.(type) {
	case []any:
		asList = x
	case string:
		for _, name := range strings.Split(x, ",") {
			asList = append(asList, strings.TrimSpace(name))
		}
	default:
		return nil
	}
	out := make([]string, 0, len(asList))
	for _, e := range asList {
		if s, ok := e.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func matchesNameFilter(names []string, filter []string) bool {
	if len(filter) == 0 {
		return true
	}
	for _, n := range names {
		stripped := n
		if len(stripped) > 0 && stripped[0] == '/' {
			stripped = stripped[1:]
		}
		for _, f := range filter {
			if stripped == f {
				return true
			}
		}
	}
	return false
}

func primaryName(names []string) string {
	if len(names) == 0 {
		return ""
	}
	n := names[0]
	if len(n) > 0 && n[0] == '/' {
		return n[1:]
	}
	return n
}

func sortAndLimit(rows []dockerRow, limit int) []dockerRow {
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].t.After(rows[j].t)
	})
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	return rows
}

func readResult(rows []dockerRow, parsedCols []datasources.ParsedColumn, failures streamFailures) datasources.ReadResult {
	out := datasources.ReadResult{
		Columns:        datasources.ColumnsFromSchema(dockerSchema),
		Rows:           make([]datasources.Row, len(rows)),
		QueryColumns:   parsedCols,
		SeverityColumn: "severity",
		Failures:       failures.neutral(),
	}
	for i, r := range rows {
		values := make([]any, len(dockerSchema))
		for j, col := range dockerSchema {
			switch col.Name {
			case "time":
				values[j] = r.t
			case "body":
				values[j] = datasources.ParseJSONExact(r.message)
			default:
				values[j] = r.data[col.Name]
			}
		}
		out.Rows[i] = datasources.Row{Time: r.t, Values: values}
	}
	return out
}

func buildGraph(rows []dockerRow, in datasources.ReadInput, failures streamFailures) datasources.Histogram {
	groupBy := strings.TrimSpace(in.GroupBy)
	segments := datasources.GroupSegments(groupBy)
	counter := datasources.NewHistogramCounter(in, groupBy != "")
	for _, r := range rows {
		var group *string
		if groupBy != "" {
			group = pickGroup(r, segments)
		}
		counter.Add(r.t, group)
	}
	return counter.Histogram(failures.neutral())
}

func pickGroup(r dockerRow, parts []string) *string {
	if len(parts) == 0 {
		return nil
	}
	if len(parts) > 1 {
		root, _ := r.data[parts[0]].(string)
		if root == "" {
			return nil
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(root), &parsed); err != nil {
			return nil
		}
		var cur any = parsed
		for _, seg := range parts[1:] {
			obj, ok := cur.(map[string]any)
			if !ok {
				return nil
			}
			cur = obj[seg]
		}
		return datasources.GroupLabel(cur)
	}
	return datasources.GroupLabel(r.data[parts[0]])
}

func parseColumns(text string) ([]datasources.ParsedColumn, datasources.FieldErrors, error) {
	return datasources.ParseColumnsFromSchema(text, dockerSchema)
}
