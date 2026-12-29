package sources

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/patch"
)

func TestApplyPatch_Source(t *testing.T) {
	cur := Input{Kind: "clickhouse", Name: "Events", Description: "old", Connection: "prod",
		Columns: []Column{{Name: "ts"}, {Name: "body"}}, DefaultChosenColumns: []string{"body"},
		Data: &ClickhouseData{Database: "logs", Table: "events"}}
	in := Input{Kind: "clickhouse", Name: "stale", Description: "new", Connection: "",
		Columns: []Column{{Name: "ts"}}, Data: &ClickhouseData{Database: "stale", Table: "events_v2"}}
	out, errs := applyPatch(cur, in, patch.Of("description", "columns", "data.table", "connection"))
	require.Empty(t, errs)
	assert.Equal(t, "Events", out.Name)
	assert.Equal(t, "new", out.Description)
	assert.Len(t, out.Columns, 1, "a list is replaced whole")
	assert.Equal(t, []string{"body"}, out.DefaultChosenColumns)
	assert.Equal(t, &ClickhouseData{Database: "logs", Table: "events_v2"}, out.Data)
	assert.Equal(t, "prod", out.Connection, "an empty connection keeps the current one")

	for _, kind := range SupportedKinds {
		stored, sent := NewData(kind), NewData(kind)
		*rowFilterField(stored), *rowFilterField(sent) = "a = 1", "a = 2"
		out, errs := applyPatch(Input{Kind: kind, Data: stored}, Input{Data: sent}, patch.Of("data.row_filter"))
		require.Empty(t, errs)
		assert.Equal(t, "a = 2", rowFilterOf(out.Data), kind)
		out, _ = applyPatch(Input{Kind: kind, Data: stored}, Input{Data: sent}, patch.Of("name"))
		assert.Equal(t, "a = 1", rowFilterOf(out.Data), "%s: not named, not changed", kind)
	}

	_, errs = applyPatch(cur, Input{Kind: "docker"}, patch.Of("name"))
	assert.Contains(t, errs, "kind")
}
