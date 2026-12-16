package starrocks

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
	plain := windowClause(src, "datetime", window)

	src.Scope = []datasources.ScopeFilter{{Column: "region", Values: []string{"eu", `it's\`}}, {Column: "team"}}
	assert.Equal(t, "`region` IN ('eu', 'it''s\\\\') AND "+plain, windowClause(src, "datetime", window),
		"the values are escaped, and a field without values adds nothing")
}

func TestRowOrder_TheSourceCanSetItsOwn(t *testing.T) {
	src := datasources.SourceContext{TimeColumn: "ts", Data: json.RawMessage(`{"database":"d","table":"t"}`)}
	assert.Equal(t, "`ts` DESC", rowOrder(src))
	src.Data = json.RawMessage(`{"database":"d","table":"t","order_by":"date_trunc('hour', ts) DESC, ts DESC"}`)
	assert.Equal(t, "date_trunc('hour', ts) DESC, ts DESC", rowOrder(src))
}

func TestDistinctValuesQuery(t *testing.T) {
	src := datasources.SourceContext{
		Columns: json.RawMessage(`{"ns":{"type":"varchar"},"region":{"type":"varchar"},"env":{"type":"varchar"}}`),
		Data:    json.RawMessage(`{"catalog":"c","database":"db","table":"lookup"}`),
	}
	got, fe, err := distinctValuesQuery(src, datasources.DistinctQuery{
		Column: "ns", Case: datasources.CaseUpper, Filter: "env = 'prod' or env = 'dev'", Search: "a'b", Limit: 100,
		Scope: []datasources.ScopeFilter{{Column: "region", Case: datasources.CaseLower, Values: []string{"eu"}}},
	}, "/*+ SET_VAR(query_timeout=5) */ ")
	require.NoError(t, err)
	require.Nil(t, fe)
	assert.Contains(t, got, "SELECT /*+ SET_VAR(query_timeout=5) */ tlsc_value, COUNT(*) OVER () AS tlsc_total FROM (SELECT DISTINCT upper(ifnull(CAST(`ns` AS STRING), '')) AS tlsc_value FROM `c`.`db`.`lookup` WHERE ")
	assert.Contains(t, got, "lower(ifnull(CAST(`region` AS STRING), '')) = 'eu'")
	assert.Contains(t, got, "instr(lower(upper(ifnull(CAST(`ns` AS STRING), ''))), lower('a''b')) > 0")
	assert.Contains(t, got, ") tlsc_values ORDER BY tlsc_value LIMIT 100")

	_, fe, err = distinctValuesQuery(src, datasources.DistinctQuery{Column: "gone"}, "")
	require.NoError(t, err)
	assert.Contains(t, fe, "column")
}
