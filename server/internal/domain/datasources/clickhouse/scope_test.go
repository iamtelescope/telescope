package clickhouse

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestWindowClause_PutsTheScopeBeforeTheTime(t *testing.T) {
	src := datasources.SourceContext{TimeColumn: "ts"}
	window := datasources.TimeRange{From: time.Unix(1, 0), To: time.Unix(2, 0)}
	plain := windowClause(src, window)

	src.Scope = []datasources.ScopeFilter{{Column: "region", Values: []string{"eu", `it's\`}}, {Column: "team"}}
	assert.Equal(t, "`region` IN ('eu', 'it''s\\\\') AND "+plain, windowClause(src, window),
		"the values are escaped, and a field without values adds nothing")
}

func TestDistinctValuesQuery(t *testing.T) {
	src := datasources.SourceContext{
		Columns: json.RawMessage(`{"ns":{"type":"String"},"region":{"type":"String"},"env":{"type":"String"}}`),
		Data:    json.RawMessage(`{"database":"db","table":"lookup","settings":"max_threads = 1"}`),
	}
	got, fe, err := distinctValuesQuery(src, datasources.DistinctQuery{
		Column: "ns", Filter: "env = 'prod' or env = 'dev'", Search: "a'b", Limit: 100,
		Scope: []datasources.ScopeFilter{{Column: "region", Values: []string{"eu"}}},
	})
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Contains(t, got, "SELECT tlsc_value, count() OVER () AS tlsc_total FROM (SELECT DISTINCT ifNull(toString(`ns`), '') AS tlsc_value FROM `db`.`lookup` WHERE `region` = 'eu' AND ifNull(toString(`ns`), '') != '' AND (")
	assert.Contains(t, got, "positionCaseInsensitiveUTF8(ifNull(toString(`ns`), ''), 'a''b') > 0")
	assert.Contains(t, got, ") ORDER BY tlsc_value LIMIT 100 SETTINGS max_threads = 1")

	got, _, err = distinctValuesQuery(src, datasources.DistinctQuery{
		Column: "ns", Case: datasources.CaseUpper, Search: "a", Limit: 100,
		Scope: []datasources.ScopeFilter{{Column: "region", Case: datasources.CaseLower, Values: []string{"eu"}}},
	})
	require.NoError(t, err)
	assert.Contains(t, got, "SELECT DISTINCT upperUTF8(ifNull(toString(`ns`), '')) AS tlsc_value")
	assert.Contains(t, got, "lowerUTF8(ifNull(toString(`region`), '')) = 'eu'", "the parent was chosen from changed values too")
	assert.Contains(t, got, "positionCaseInsensitiveUTF8(upperUTF8(ifNull(toString(`ns`), '')), 'a') > 0")

	_, fe, err = distinctValuesQuery(src, datasources.DistinctQuery{Column: "gone"})
	require.NoError(t, err)
	assert.Contains(t, fe, "column")
}
