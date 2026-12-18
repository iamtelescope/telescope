package clickhouse

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGroupedGraphQuery(t *testing.T) {
	got := groupedGraphQuery("intDiv(toUnixTimestamp64Milli(ts), 1000) * 1000", "toString(level)", "`db`.`logs`", "(true)", 2, " SETTINGS max_threads = 1")
	assert.Equal(t, "SELECT tlsc_t as t, sum(tlsc_n) as Count, if(tlsc_top, tlsc_v, '') as `telescope_group`, tlsc_top FROM ("+
		"SELECT tlsc_t, tlsc_v, tlsc_n, dense_rank() OVER (ORDER BY tlsc_vn DESC, tlsc_v) <= 2 as tlsc_top FROM ("+
		"SELECT tlsc_t, tlsc_v, tlsc_n, sum(tlsc_n) OVER (PARTITION BY tlsc_v) as tlsc_vn FROM ("+
		"SELECT intDiv(toUnixTimestamp64Milli(ts), 1000) * 1000 as tlsc_t, ifNull(toString(level), '') as tlsc_v, COUNT() as tlsc_n FROM `db`.`logs` WHERE (true) GROUP BY tlsc_t, tlsc_v))) "+
		"GROUP BY t, `telescope_group`, tlsc_top ORDER BY t SETTINGS max_threads = 1", got)
}
