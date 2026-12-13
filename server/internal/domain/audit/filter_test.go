package audit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterSchema_NamesEveryFieldWithAFlyQLType(t *testing.T) {
	schema := FilterSchema()
	require.Len(t, schema, len(Filter.Fields()))
	byName := map[string]FilterField{}
	for _, f := range schema {
		require.Contains(t, []string{"string", "int", "date", "json"}, f.Type, f.Name)
		require.NotNil(t, f.Values, f.Name)
		byName[f.Name] = f
	}
	assert.Equal(t, "int", byName["target_id"].Type)
	assert.Equal(t, "json", byName["changes"].Type)
	assert.Equal(t, "date", byName["create_time"].Type)
	assert.Contains(t, byName["action"].Values, string(SourceUpdate))
	assert.Len(t, byName["action"].Values, len(Actions()), "every action in the catalog is offered")
	assert.Equal(t, []string{OutcomeOK, OutcomeDenied}, byName["outcome"].Values)
}
