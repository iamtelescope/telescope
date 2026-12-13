package clickhouse

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGroupedGraphQuery(t *testing.T) {
	got := groupedGraphQuery("intDiv(toUnixTimestamp64Milli(ts), 1000) * 1000", "toString(level)", "`db`.`logs`", "(true)", 2, "")
	assert.Equal(t, "SELECT intDiv(toUnixTimestamp64Milli(ts), 1000) * 1000 as t, COUNT() as Count, "+
		"if((ifNull(toString(level), '') as telescope_group_value) IN "+
		"(SELECT ifNull(toString(level), '') as telescope_group_key FROM `db`.`logs` WHERE (true) GROUP BY telescope_group_key ORDER BY COUNT() DESC, telescope_group_key LIMIT 2) "+
		"as telescope_group_top, telescope_group_value, '') as `telescope_group`, telescope_group_top "+
		"FROM `db`.`logs` WHERE (true) GROUP BY t, `telescope_group`, telescope_group_top ORDER BY t", got)
}
