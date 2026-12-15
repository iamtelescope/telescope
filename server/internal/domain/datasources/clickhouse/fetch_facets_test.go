package clickhouse

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFacetsQuery_OneTotalAndOneBranchPerColumn(t *testing.T) {
	q := facetsQuery("`db`.`t`", "w", []string{"level", "we`ird"}, 100, " SETTINGS max_threads=2")
	assert.Equal(t, 2, strings.Count(q, " UNION ALL "))
	assert.Contains(t, q, "SELECT toInt32(-1) AS tlsc_f, CAST(NULL AS Nullable(String)) AS tlsc_v, count() AS tlsc_n FROM `db`.`t` WHERE w")
	assert.Contains(t, q, "toInt32(0) AS tlsc_f, CAST(toString(`level`) AS Nullable(String)) AS tlsc_v")
	assert.Contains(t, q, "toInt32(1) AS tlsc_f, CAST(toString(`we``ird`) AS Nullable(String)) AS tlsc_v", "the name is quoted, not pasted")
	assert.Contains(t, q, "ORDER BY tlsc_n DESC, tlsc_v LIMIT 101)", "one more than the limit shows whether there are more")
	assert.True(t, strings.HasSuffix(q, ") SETTINGS max_threads=2"), "the settings apply to the whole query")
}
