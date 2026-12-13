package docker

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReadResult(t *testing.T) {
	ts := time.Date(2026, 11, 24, 10, 0, 0, 123456789, time.UTC)
	row := dockerRow{
		t:       ts,
		message: `{"id": 12345678901234567890}`,
		data: map[string]any{
			"time":               ts,
			"severity":           "warn",
			"container_id":       "abcdef123456789",
			"container_short_id": "abcdef123456",
			"container_name":     "api",
			"status":             "running",
			"stream":             "stdout",
			"labels":             map[string]string{"a": "b"},
		},
	}
	r := readResult([]dockerRow{row}, nil, streamFailures{attempted: 3, failed: 1, first: "api: boom"})

	require.Len(t, r.Rows, 1)
	assert.Equal(t, ts, r.Rows[0].Time)
	assert.Equal(t, "severity", r.SeverityColumn)
	assert.Equal(t, 1, r.Failures.Failed)
	assert.Equal(t, "warn", r.Rows[0].Values[r.ColumnIndex("severity")])
	assert.Equal(t, "api", r.Rows[0].Values[r.ColumnIndex("container_name")])
	assert.Equal(t, map[string]any{"id": json.Number("12345678901234567890")}, r.Rows[0].Values[r.ColumnIndex("body")])
	assert.Len(t, r.Columns, len(dockerSchema))
}
