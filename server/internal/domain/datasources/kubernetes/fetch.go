package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/severity"
	"github.com/iamtelescope/telescope/internal/store"
)

type k8sRow struct {
	t        time.Time
	severity string
	message  string
	data     map[string]any
}

func (k *kubernetesDS) FetchData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	rows, parsedCols, failures, fieldErrs, err := k.collectRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.ReadResult{}, fieldErrs, err
	}
	sortRowsDesc(rows)
	total := len(rows)
	limited := rows
	if in.Limit > 0 && total > in.Limit {
		limited = rows[:in.Limit]
	}
	out := readResult(limited, parsedCols, failures)
	out.Matched = total
	return out, nil, nil
}

func (k *kubernetesDS) FetchGraphData(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
	rows, _, failures, fieldErrs, err := k.collectRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.Histogram{}, fieldErrs, err
	}
	return buildGraph(rows, in, strings.TrimSpace(in.GroupBy), false, failures), nil, nil
}

func (k *kubernetesDS) FetchDataAndGraph(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	rows, parsedCols, failures, fieldErrs, err := k.collectRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.DataAndGraph{}, fieldErrs, err
	}

	groupBy := strings.TrimSpace(in.GroupBy)
	graph := buildGraph(rows, in, groupBy, groupBy == "", failures)
	var facets *datasources.Facets
	if len(in.FacetColumns) > 0 {
		f := countFacets(rows, in)
		facets = &f
	}

	sortRowsDesc(rows)
	limited := rows
	if in.Limit > 0 && len(rows) > in.Limit {
		limited = rows[:in.Limit]
	}
	return datasources.DataAndGraph{
		Read:   readResult(limited, parsedCols, failures),
		Graph:  graph,
		Facets: facets,
	}, nil, nil
}

func (k *kubernetesDS) FetchFacets(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	rows, _, _, fieldErrs, err := k.collectRows(ctx, src, connData, in)
	if err != nil || fieldErrs != nil {
		return datasources.Facets{}, fieldErrs, err
	}
	return countFacets(rows, in), nil, nil
}

func countFacets(rows []k8sRow, in datasources.ReadInput) datasources.Facets {
	counter := datasources.NewFacetCounter(in.FacetColumns)
	for _, r := range rows {
		counter.Add(r.data)
	}
	return counter.Facets(in.FacetValueLimit())
}

func (k *kubernetesDS) collectRows(ctx context.Context, src datasources.SourceContext, connData json.RawMessage, in datasources.ReadInput) ([]k8sRow, []datasources.ParsedColumn, datasources.StreamFailures, datasources.FieldErrors, error) {
	var none datasources.StreamFailures
	parsedCols, colErrs, colErr := parseColumns(in.Columns)
	if colErr != nil || colErrs != nil {
		return nil, nil, none, colErrs, colErr
	}

	var queryRoot *flyql.Node
	if strings.TrimSpace(in.Query) != "" {
		res, perr := flyql.Parse(in.Query)
		if perr != nil {
			return nil, nil, none, datasources.FieldErrors{"query": perr.Error()}, nil
		}
		queryRoot = res.Root
	}

	helper, err := k.buildHelper(src.ID, connData, src.Data, in.ContextColumns)
	if err != nil {
		return nil, nil, none, nil, err
	}

	if err := helper.validate(); err != nil {
		return nil, nil, none, nil, err
	}
	ctxSet := helper.scopedContexts()
	if len(ctxSet) == 0 {
		return nil, nil, none, nil, errors.New("No contexts available")
	}
	if pending := helper.pendingContexts(ctx, ctxSet); len(pending) > 0 {
		return nil, nil, none, nil, errMetadataNotReady(pending)
	}

	namespaces := helper.getNamespaces(ctx)
	totalNS := 0
	for _, nss := range namespaces {
		totalNS += len(nss)
	}
	if totalNS == 0 {
		if errMsg := helper.namespaceErrors(); errMsg != "" {
			return nil, nil, none, nil, fmt.Errorf("Failed to fetch namespaces: %s", errMsg)
		}
		return nil, nil, none, nil, errors.New("No namespaces found matching the filters")
	}

	_, summary, err := helper.matchPodContainers(ctx, 1)
	if err != nil {
		return nil, nil, none, nil, err
	}
	if summary.Containers == 0 {
		return nil, nil, none, nil, errors.New("No pods found matching the filters")
	}
	limit := helper.params.maxStreams
	cond := streamCondition(queryRoot)
	count := summary.Containers
	var streams []store.K8sPodContainer
	if cond != nil || limit <= 0 || count <= limit {
		streams, _, err = helper.matchPodContainers(ctx, 0)
		if err != nil {
			return nil, nil, none, nil, err
		}
		streams = narrowStreams(streams, cond)
		count = len(streams)
	}
	if limit > 0 && count > limit {
		return nil, nil, none, nil, fmt.Errorf(
			"This scope resolves to %d streams, above this source's limit of %d. Narrow the scope with the context column scope or containers_flyql_filter, or with a condition on %s in the query, or raise Max streams in the source settings.",
			count, limit, streamColumnNames)
	}
	if count == 0 {
		return nil, parsedCols, none, nil, nil
	}

	entries, attempted := helper.getLogs(ctx, streams, in.Range)

	// A read that failed is not a window with nothing in it. Every stream
	// failing is a failed query; some of them failing is a result the user has
	// to be told is partial, because the rows and the graph are both short by
	// however much those streams held.
	failed, firstErr := helper.logReadFailures()
	if failed > 0 && failed == attempted {
		return nil, nil, none, nil, fmt.Errorf("Failed to read logs from any of the %d selected streams: %s", attempted, firstErr)
	}
	failures := datasources.StreamFailures{Attempted: attempted, Failed: failed, FirstError: firstErr}

	evaluator := flymatcher.NewEvaluator()
	severityRules := severity.Compile(src.SeverityRules)
	flyqlErrLogged := false
	rows := make([]k8sRow, 0, len(entries))
	for _, e := range entries {
		data := entryToRowData(e)

		sev := severityFor(data, src.SeverityColumn, severityRules, e.message)
		data["severity"] = severityValue(sev)

		if queryRoot != nil {
			match, eerr := evaluator.Evaluate(queryRoot, flymatcher.NewRecord(data))
			if eerr != nil {
				if !flyqlErrLogged {
					slog.Default().LogAttrs(ctx, slog.LevelWarn,
						"kubernetes flyql evaluator error (logging once per request)",
						slog.String("error", eerr.Error()))
					flyqlErrLogged = true
				}
				continue
			}
			if !match {
				continue
			}
		}
		rows = append(rows, k8sRow{
			t:        e.timestamp,
			severity: sev,
			message:  e.message,
			data:     data,
		})
	}
	return rows, parsedCols, failures, nil, nil
}

func entryToRowData(e logEntry) map[string]any {
	return map[string]any{
		"time":        e.timestamp,
		"context":     e.context,
		"namespace":   e.namespace,
		"pod":         e.pod,
		"container":   e.container,
		"node":        e.node,
		"labels":      datasources.StringMapValue(e.labels),
		"annotations": datasources.StringMapValue(e.annotations),
		"body":        datasources.ParseJSONStringValue(e.message),
		"status":      e.status,
	}
}

func severityFor(data map[string]any, severityColumn string, rules *severity.Extractor, message string) string {
	if severityColumn != "" {
		if v, ok := data[severityColumn]; ok && v != nil {
			return fmt.Sprintf("%v", v)
		}
	}
	if rules == nil {
		return ""
	}
	return rules.Apply(message)
}

func severityValue(sev string) any {
	if sev == "" {
		return nil
	}
	return sev
}

func readResult(rows []k8sRow, parsedCols []datasources.ParsedColumn, failures datasources.StreamFailures) datasources.ReadResult {
	out := datasources.ReadResult{
		Columns:        datasources.ColumnsFromSchema(k8sSchema),
		Rows:           make([]datasources.Row, len(rows)),
		QueryColumns:   parsedCols,
		SeverityColumn: "severity",
		Failures:       failures,
	}
	for i, r := range rows {
		values := make([]any, len(k8sSchema))
		for j, col := range k8sSchema {
			switch col.Name {
			case "time":
				values[j] = r.t.UTC()
			case "severity":
				values[j] = severityValue(r.severity)
			case "body":
				values[j] = datasources.ParseJSONExact(r.message)
			default:
				values[j] = r.data[col.Name]
			}
		}
		out.Rows[i] = datasources.Row{Time: r.t.UTC(), Values: values}
	}
	return out
}

func sortRowsDesc(rows []k8sRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].t.After(rows[j].t)
	})
}

func buildGraph(rows []k8sRow, in datasources.ReadInput, groupBy string, groupBySeverity bool, failures datasources.StreamFailures) datasources.Histogram {
	segments := datasources.GroupSegments(groupBy)
	counter := datasources.NewHistogramCounter(in, groupBySeverity || groupBy != "")
	for _, r := range rows {
		var group *string
		switch {
		case groupBySeverity:
			group = datasources.GroupLabel(r.severity)
		case groupBy != "":
			group = pickGroup(r, segments)
		}
		counter.Add(r.t, group)
	}
	return counter.Histogram(failures)
}

func pickGroup(r k8sRow, parts []string) *string {
	if len(parts) == 0 {
		return nil
	}
	if len(parts) > 1 {
		root, ok := r.data[parts[0]]
		if !ok {
			return nil
		}
		cur := jsonAny(root)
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

func jsonAny(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case map[string]string:
		m := make(map[string]any, len(x))
		for k, val := range x {
			m[k] = val
		}
		return m
	case string:
		var parsed any
		if err := json.Unmarshal([]byte(x), &parsed); err == nil {
			return parsed
		}
	}
	return v
}

func parseColumns(text string) ([]datasources.ParsedColumn, datasources.FieldErrors, error) {
	return datasources.ParseColumnsFromSchema(text, k8sSchema)
}
