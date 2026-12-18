package clickhouse

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func noMaps(string) bool { return false }

func facetInput(limit int, columns ...string) datasources.ReadInput {
	return datasources.ReadInput{FacetColumns: columns, FacetLimit: limit}
}

func TestFacetsQuery_OneTotalAndOneBranchPerColumn(t *testing.T) {
	q, err := facetsQuery("`db`.`t`", "w", "", facetInput(100, "level", "we`ird"), noMaps, " SETTINGS max_threads=2")
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(q, " UNION ALL "))
	assert.Contains(t, q, "SELECT toInt32(-1) AS tlsc_f, CAST(NULL AS Nullable(String)) AS tlsc_k, CAST(NULL AS Nullable(String)) AS tlsc_v, count() AS tlsc_n, toUInt64(0) AS tlsc_m, toUInt64(0) AS tlsc_kn, toUInt64(0) AS tlsc_km FROM `db`.`t` WHERE w")
	assert.Contains(t, q, "CAST(toString(`level`) AS Nullable(String)) AS tlsc_v")
	assert.Contains(t, q, "CAST(toString(`we``ird`) AS Nullable(String)) AS tlsc_v", "the name is quoted, not pasted")
	assert.Contains(t, q, "ORDER BY tlsc_n DESC, tlsc_v LIMIT 101)", "one more than the limit shows whether there are more")
	assert.True(t, strings.HasSuffix(q, ") SETTINGS max_threads=2"), "the settings apply to the whole query")
}

func TestFacetsQuery_CountsTheNarrowedRowsInTheSamePass(t *testing.T) {
	q, err := facetsQuery("`db`.`t`", "w", "level = 'error'", facetInput(100, "level"), noMaps, "")
	require.NoError(t, err)
	assert.Equal(t, 2, strings.Count(q, "countIf(level = 'error') AS tlsc_m"), "the total and the column")
}

func TestFacetsQuery_AMapColumnIsReadOnceForAllItsKeys(t *testing.T) {
	q, err := facetsQuery("`db`.`t`", "w", "level = 'error'", facetInput(100, "we`ird"), func(string) bool { return true }, "")
	require.NoError(t, err)
	assert.Contains(t, q, "FROM `db`.`t` ARRAY JOIN arrayZip(mapKeys(`we``ird`), mapValues(`we``ird`)) AS tlsc_kv WHERE w GROUP BY tlsc_k, tlsc_v")
	assert.Equal(t, 2, strings.Count(q, "`db`.`t`"), "the total and one read for every key")
	assert.Contains(t, q, "tlsc_r <= 101")
	assert.Contains(t, q, "tlsc_kr <= 201", "one more than the keys shown says there are more")
	assert.Contains(t, q, "countIf(level = 'error') AS tlsc_m FROM `db`.`t` ARRAY JOIN")
}

func TestFacetsQuery_SearchAndOneKey(t *testing.T) {
	in := facetInput(100, "level")
	in.FacetSearch = "it's"
	q, err := facetsQuery("`db`.`t`", "w", "", in, noMaps, "")
	require.NoError(t, err)
	assert.Contains(t, q, "WHERE positionCaseInsensitiveUTF8(ifNull(tlsc_v, ''), '"+escapeStringLit("it's")+"') > 0 ORDER BY tlsc_n DESC, tlsc_v LIMIT 101")
	assert.Contains(t, q, "sum(tlsc_n) OVER () AS tlsc_kn")

	key := "a'b"
	in = facetInput(100, "attrs")
	in.FacetKey = &key
	q, err = facetsQuery("`db`.`t`", "w", "", in, func(string) bool { return true }, "")
	require.NoError(t, err)
	assert.Contains(t, q, "WHERE (w) AND toString(tlsc_kv.1) = '"+escapeStringLit(key)+"' GROUP BY")
}

func TestFacetsQuery_LikeIsTheFlyQLOperator(t *testing.T) {
	for pattern, want := range map[string]string{
		`45%58`:  `WHERE tlsc_v ILIKE '45%58' ORDER BY`,
		`100\%`:  `WHERE tlsc_v ILIKE '100\\%' ORDER BY`,
		`trail\`: `WHERE tlsc_v ILIKE 'trail\\\\' ORDER BY`,
		`it's`:   `WHERE tlsc_v ILIKE 'it\'s' ORDER BY`,
	} {
		in := facetInput(100, "level")
		in.FacetSearch, in.FacetSearchLike = pattern, true
		q, err := facetsQuery("`db`.`t`", "w", "", in, noMaps, "")
		require.NoError(t, err)
		assert.Contains(t, q, want, pattern)
	}
}
