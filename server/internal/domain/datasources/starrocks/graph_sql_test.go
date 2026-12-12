package starrocks

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestGroupedGraphQuery(t *testing.T) {
	got := groupedGraphQuery("", "(ms DIV 1000) * 1000", "level", "`db`.`logs`", "(true)", 2)
	assert.Equal(t, "SELECT s.t as t, COUNT(*) as Count, if(k.telescope_group_key IS NULL, '', s.telescope_group_value) as `telescope_group`, if(k.telescope_group_key IS NULL, 0, 1) as telescope_group_top"+
		" FROM (SELECT (ms DIV 1000) * 1000 as t, ifnull(cast(level as string), '') as telescope_group_value FROM `db`.`logs` WHERE (true)) s"+
		" LEFT JOIN (SELECT ifnull(cast(level as string), '') as telescope_group_key FROM `db`.`logs` WHERE (true) GROUP BY telescope_group_key ORDER BY COUNT(*) DESC, telescope_group_key LIMIT 2) k"+
		" ON s.telescope_group_value = k.telescope_group_key"+
		" GROUP BY s.t, `telescope_group`, telescope_group_top ORDER BY t", got)
}
