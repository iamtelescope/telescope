package starrocks

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func noMaps(string) bool { return false }

func facetInput(limit int, columns ...string) datasources.ReadInput {
	return datasources.ReadInput{FacetColumns: columns, FacetLimit: limit}
}

func TestFacetsQuery_OneTotalAndOneBranchPerColumn(t *testing.T) {
	q := facetsQuery("/*+ SET_VAR(query_timeout=5) */ ", "`c`.`d`.`t`", "w", "", facetInput(10, "level", "we`ird"), noMaps)
	assert.True(t, strings.HasPrefix(q, "SELECT /*+ SET_VAR(query_timeout=5) */ tlsc_f, tlsc_k, tlsc_v, tlsc_n, tlsc_m, tlsc_kn, tlsc_km FROM ("))
	assert.Equal(t, 2, strings.Count(q, " UNION ALL "))
	assert.Contains(t, q, "SELECT -1 AS tlsc_f, CAST(NULL AS VARCHAR) AS tlsc_k, CAST(NULL AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n, 0 AS tlsc_m, 0 AS tlsc_kn, 0 AS tlsc_km FROM `c`.`d`.`t` WHERE w")
	assert.Contains(t, q, "CAST(`we``ird` AS VARCHAR) AS tlsc_v", "the name is quoted, not pasted")
	assert.Contains(t, q, "ORDER BY tlsc_n DESC, tlsc_v LIMIT 11) tlsc_facet_1")
}

func TestFacetsQuery_CountsTheNarrowedRowsInTheSamePass(t *testing.T) {
	q := facetsQuery("", "`d`.`t`", "w", "level = 'error'", facetInput(10, "level"), noMaps)
	assert.Equal(t, 2, strings.Count(q, "COUNT(IF(level = 'error', 1, NULL)) AS tlsc_m"), "the total and the column")
}

func TestFacetsQuery_AMapColumnIsReadOnceForAllItsKeys(t *testing.T) {
	q := facetsQuery("", "`d`.`t`", "w", "", facetInput(10, "we`ird"), func(string) bool { return true })
	assert.Contains(t, q, "FROM `d`.`t`, UNNEST(MAP_KEYS(`we``ird`), MAP_VALUES(`we``ird`)) AS tlsc_u(tlsc_uk, tlsc_uv) WHERE w AND tlsc_uk IS NOT NULL GROUP BY tlsc_k, tlsc_v")
	assert.Equal(t, 2, strings.Count(q, "`d`.`t`"), "the total and one read for every key")
	assert.Contains(t, q, "tlsc_r <= 11")
	assert.Contains(t, q, "tlsc_kr <= 201")
}

func TestFacetsQuery_SearchAndOneKey(t *testing.T) {
	in := facetInput(100, "level")
	in.FacetSearch = "it's"
	q := facetsQuery("", "`d`.`t`", "w", "", in, noMaps)
	assert.Contains(t, q, "WHERE LOCATE(LOWER('"+escapeStringLit("it's")+"'), LOWER(tlsc_v)) > 0 ORDER BY tlsc_n DESC, tlsc_v LIMIT 101")

	key := "a'b"
	in = facetInput(100, "attrs")
	in.FacetKey = &key
	q = facetsQuery("", "`d`.`t`", "w", "", in, func(string) bool { return true })
	assert.Contains(t, q, "WHERE (w) AND CAST(tlsc_uk AS VARCHAR) = '"+escapeStringLit(key)+"' AND tlsc_uk IS NOT NULL GROUP BY")
}
