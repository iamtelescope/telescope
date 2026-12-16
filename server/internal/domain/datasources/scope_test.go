package datasources

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestRefuseScopeColumn(t *testing.T) {
	scope := []ScopeFilter{{Column: "region"}}
	assert.Nil(t, RefuseScopeColumn("body = 'region'", scope))
	assert.Nil(t, RefuseScopeColumn("region = 'eu'", nil))
	for _, query := range []string{"region = 'eu'", "body = 'a' and (level = 'b' or not region in ['eu'])", "region.sub = 1"} {
		assert.Contains(t, RefuseScopeColumn(query, scope)["query"], "The column region is a scope field", query)
	}
}

func TestUsedScopeColumns(t *testing.T) {
	scope := []ScopeFilter{{Column: "region"}, {Column: "ns"}}
	assert.Equal(t, []string{"region", "ns"}, UsedScopeColumns("region = 'eu' and (body = 'a' or ns.sub = 'b')", scope))
	assert.Empty(t, UsedScopeColumns("body = 'region'", scope))
	assert.Empty(t, UsedScopeColumns("region = ", scope), "a query that is not valid is not the fault of the scope")
}
