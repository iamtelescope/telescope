package starrocks

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestWindowClause_HasTheRowFilter(t *testing.T) {
	src := datasources.SourceContext{TimeColumn: "ts", Scope: []datasources.ScopeFilter{{Column: "region", Values: []string{"eu"}}}}
	window := datasources.TimeRange{From: time.Unix(1, 0), To: time.Unix(2, 0)}
	plain := windowClause(src, "datetime", window)
	src.RowFilter = "a = 1 OR b = 2"
	assert.Equal(t, "(a = 1 OR b = 2) AND "+plain, windowClause(src, "datetime", window))
}

func TestDistinctValuesQuery_HasTheRowFilter(t *testing.T) {
	src := datasources.SourceContext{
		Columns: json.RawMessage(`{"ns":{"type":"varchar"}}`),
		Data:    json.RawMessage(`{"database":"d","table":"t"}`),
	}
	q := datasources.DistinctQuery{Column: "ns", Limit: 1}
	got, _, err := distinctValuesQuery(src, q, "")
	require.NoError(t, err)
	assert.NotContains(t, got, "WHERE (")
	src.RowFilter = "a = 1 OR b = 2"
	got, _, err = distinctValuesQuery(src, q, "")
	require.NoError(t, err)
	assert.Contains(t, got, "WHERE (a = 1 OR b = 2) AND ")
}

func TestRowFilterProbe(t *testing.T) {
	src := datasources.SourceContext{RowFilter: "a = 1 OR b = 2", Data: json.RawMessage(`{"catalog":"c","database":"d","table":"t"}`)}
	assert.Equal(t, "SELECT /*+ SET_VAR(query_timeout=5) */ 1 FROM `c`.`d`.`t` WHERE (a = 1 OR b = 2) LIMIT 0", rowFilterProbe(src, "/*+ SET_VAR(query_timeout=5) */ "))
}
