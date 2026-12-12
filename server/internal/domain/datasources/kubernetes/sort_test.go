package kubernetes

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

type sortedRows struct {
	datasources.DataSource
	rows []k8sRow
}

func (sortedRows) ReadsWholeWindow() bool { return true }

func (s sortedRows) FetchData(_ context.Context, _ datasources.SourceContext, _ json.RawMessage, in datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	var in_ []k8sRow
	for _, r := range s.rows {
		if in.Range.Contains(r.t) {
			in_ = append(in_, r)
		}
	}
	sortRowsDesc(in_)
	if in.Limit > 0 && len(in_) > in.Limit {
		in_ = in_[:in.Limit]
	}
	return readResult(in_, nil, datasources.StreamFailures{}), nil, nil
}

func TestPages_RowsOfOneMillisecondAreNeitherLostNorRepeated(t *testing.T) {
	base := time.Date(2026, 12, 8, 14, 50, 14, 0, time.UTC)
	var rows []k8sRow
	for _, nanos := range []int{56073025, 56091995, 56097375, 56377648, 51117173, 51117999, 40000001, 40000002, 12000000, 56500000} {
		rows = append(rows, k8sRow{t: base.Add(time.Duration(nanos)), message: "m"})
	}
	ds := sortedRows{rows: rows}
	window := datasources.TimeRange{From: base, To: base.Add(time.Second)}

	seen := map[time.Time]int{}
	var order []time.Time
	in := datasources.ReadInput{Range: window, Columns: "time"}
	for pages := 0; ; pages++ {
		require.Less(t, pages, 20, "the cursor does not end")
		page, fe, err := datasources.ReadPage(context.Background(), ds, datasources.SourceContext{}, nil, in, 3)
		require.NoError(t, err)
		require.Nil(t, fe)
		for _, r := range page.Rows {
			seen[r.Time]++
			order = append(order, r.Time)
		}
		if page.Next == nil {
			break
		}
		in.Range = datasources.TimeRange{From: window.From, To: page.Next.Before}
	}
	assert.Len(t, seen, len(rows), "every row comes")
	for at, n := range seen {
		assert.Equal(t, 1, n, "the row of %s comes one time", at.Format(time.RFC3339Nano))
	}
	for i := 1; i < len(order); i++ {
		assert.True(t, order[i-1].After(order[i]), "row %d is not newer than row %d", i-1, i)
	}
}

func TestCheckContextColumns_TheFormOfAScopeAndOfTheFilter(t *testing.T) {
	k := &kubernetesDS{}
	for _, good := range []map[string]any{
		nil,
		{"scope": "*:prod:*:*"},
		{"scope": "*:prod:api:*, arn:aws:eks:eu-west-1:1:cluster/a:prod:api:app"},
		{"scope": []any{"*:prod:*:*"}},
		{"containers_flyql_filter": "namespace = 'prod' and labels.app = 'api'"},
	} {
		assert.Empty(t, k.CheckContextColumns(good), "%v", good)
	}
	assert.Equal(t,
		`scope: "clickplane" is not a path. A path has four parts, context:namespace:workload:container, with * for any value. For example *:clickplane:*:* is every container of the namespace clickplane.`,
		k.CheckContextColumns(map[string]any{"scope": "clickplane"}))
	assert.Contains(t, k.CheckContextColumns(map[string]any{"scope": "*:prod:*:*,prod:api"}), `"prod:api" is not a path`)
	assert.Contains(t, k.CheckContextColumns(map[string]any{"scope": "*:prod::*"}), "is not a path")
	assert.Contains(t, k.CheckContextColumns(map[string]any{"containers_flyql_filter": "namespace = "}), "containers_flyql_filter:")
	assert.Contains(t, k.CheckContextColumns(map[string]any{"containers_flyql_filter": "no_such_column = 'a'"}), "containers_flyql_filter:")
}
