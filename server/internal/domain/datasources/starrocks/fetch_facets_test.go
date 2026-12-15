package starrocks

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFacetsQuery_OneTotalAndOneBranchPerColumn(t *testing.T) {
	q := facetsQuery("/*+ SET_VAR(query_timeout=5) */ ", "`c`.`d`.`t`", "w", []string{"level", "we`ird"}, 10)
	assert.True(t, strings.HasPrefix(q, "SELECT /*+ SET_VAR(query_timeout=5) */ tlsc_f, tlsc_v, tlsc_n FROM ("))
	assert.Equal(t, 2, strings.Count(q, " UNION ALL "))
	assert.Contains(t, q, "SELECT -1 AS tlsc_f, CAST(NULL AS VARCHAR) AS tlsc_v, COUNT(*) AS tlsc_n FROM `c`.`d`.`t` WHERE w")
	assert.Contains(t, q, "SELECT 1 AS tlsc_f, CAST(`we``ird` AS VARCHAR) AS tlsc_v", "the name is quoted, not pasted")
	assert.Contains(t, q, "ORDER BY tlsc_n DESC, tlsc_v LIMIT 11) tlsc_facet_1")
}
