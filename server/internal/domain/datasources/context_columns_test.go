package datasources

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCheckContextColumns(t *testing.T) {
	assert.Empty(t, CheckContextColumns("clickhouse", nil))
	assert.Empty(t, CheckContextColumns("kubernetes", map[string]any{"scope": "*:prod:*:*", "containers_flyql_filter": "pod = 'a'"}))
	assert.Empty(t, CheckContextColumns("docker", map[string]any{"container": "web"}))

	assert.Equal(t, "This source has no context columns; unknown: bar, foo.",
		CheckContextColumns("clickhouse", map[string]any{"foo": "1", "bar": "2"}))
	assert.Equal(t, "Unknown context column: namespace. This source has: scope, containers_flyql_filter.",
		CheckContextColumns("kubernetes", map[string]any{"namespace": "prod", "scope": "*:prod:*:*"}))

	for _, kind := range []string{"docker", "kubernetes"} {
		for _, c := range ContextColumnsOf(kind) {
			assert.NotEmpty(t, c.Description, c.Name)
		}
	}
	assert.Empty(t, ContextColumnsOf("starrocks"))
}
