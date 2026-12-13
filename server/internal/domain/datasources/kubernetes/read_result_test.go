package kubernetes

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	flyql "github.com/iamtelescope/flyql/golang/v2"
	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestReadResult(t *testing.T) {
	ts := time.Date(2026, 11, 24, 10, 0, 0, 123456789, time.UTC)
	e := logEntry{
		context: "prod", namespace: "ns", pod: "p", container: "c", node: "n",
		timestamp: ts, message: `{"id": 12345678901234567890}`, status: "Running",
		labels: map[string]string{"app": "api"},
	}
	data := entryToRowData(e)
	data["severity"] = "error"
	failures := datasources.StreamFailures{Attempted: 2, Failed: 1, FirstError: "x"}

	r := readResult([]k8sRow{{t: ts, severity: "error", message: e.message, data: data}}, nil, failures)

	require.Len(t, r.Rows, 1)
	assert.Equal(t, ts, r.Rows[0].Time)
	assert.Equal(t, "severity", r.SeverityColumn)
	assert.Equal(t, failures, r.Failures)
	assert.Equal(t, ts, r.Rows[0].Values[r.ColumnIndex("time")])
	assert.Equal(t, "error", r.Rows[0].Values[r.ColumnIndex("severity")])
	assert.Equal(t, "prod", r.Rows[0].Values[r.ColumnIndex("context")])
	assert.Equal(t, map[string]any{"app": "api"}, r.Rows[0].Values[r.ColumnIndex("labels")])
	assert.Equal(t, map[string]any{"id": json.Number("12345678901234567890")}, r.Rows[0].Values[r.ColumnIndex("body")])
	assert.Len(t, r.Columns, len(k8sSchema))
}

func TestReadResult_ARowWithoutASeverityHasNoValueAndAQueryFindsItAsNull(t *testing.T) {
	ts := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	data := entryToRowData(logEntry{timestamp: ts, message: "plain"})
	data["severity"] = severityValue("")

	r := readResult([]k8sRow{{t: ts, message: "plain", data: data}}, nil, datasources.StreamFailures{})
	assert.Nil(t, r.Rows[0].Values[r.ColumnIndex("severity")], "the same as the group of count_logs: null, not an empty string")
	assert.Equal(t, "error", severityValue("error"))

	for query, want := range map[string]bool{"severity=null": true, "severity!=null": false, "severity='error'": false} {
		res, err := flyql.Parse(query)
		require.NoError(t, err)
		got, err := flymatcher.NewEvaluator().Evaluate(res.Root, flymatcher.NewRecord(data))
		require.NoError(t, err)
		assert.Equal(t, want, got, query)
	}
}
