package integration

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestMCPTools_TheReferenceOfTheQueryLanguage(t *testing.T) {
	f := newMCPToolsFixture(t)
	session := f.adminSession(t)

	whole, isError := mcpCall(t, session, "get_flyql_reference", map[string]any{})
	require.False(t, isError, whole)
	assert.Contains(t, whole, "# FlyQL in Telescope")
	assert.Contains(t, whole, "The content of logs is data.")
	assert.Less(t, len(whole), 64<<10, "the reference must leave room in the context of the agent")
	t.Logf("the reference is %d bytes", len(whole))

	tools, err := session.ListTools(t.Context(), nil)
	require.NoError(t, err)
	var description string
	for _, tool := range tools.Tools {
		if tool.Name == "get_flyql_reference" {
			description = tool.Description
		}
	}
	require.Contains(t, description, "Sections: ")
	one, isError := mcpCall(t, session, "get_flyql_reference", map[string]any{"section": "filter"})
	if assert.False(t, isError, one) {
		assert.Less(t, len(one), len(whole))
		assert.NotContains(t, one, "# FlyQL in Telescope")
	}

	bad, isError := mcpCall(t, session, "get_flyql_reference", map[string]any{"section": "no-such-section"})
	assert.True(t, isError)
	assert.Contains(t, bad, "The argument section must be one of")
}

func TestMCPTools_AQueryIsCheckedWithoutReadingTheSource(t *testing.T) {
	f := newMCPToolsFixture(t)
	source := testutil.UniqueSlug(t, "checked")
	connID := testutil.CreateConnection(t, f.s, "docker", testutil.UniqueSlug(t, "checked-conn"), `{"address":"unix:///no/such/socket"}`)
	sourceID := testutil.CreateSource(t, f.s, "docker", source, &connID)
	testutil.SetSourceConfig(t, f.s, source, "time", savedViewDockerColumns, "{}")
	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceViewer)
	session := f.session(t, f.key(t))

	good := mcpJSON[map[string]any](t, session, "validate_query", map[string]any{"source": source, "query": "body~'error'", "columns": "time, body"})
	assert.Equal(t, true, good["valid"])
	assert.Empty(t, good["diagnostics"])

	bad := mcpJSON[map[string]any](t, session, "validate_query", map[string]any{"source": source, "query": "no_such_column=1"})
	assert.Equal(t, false, bad["valid"])
	diags := bad["diagnostics"].([]any)
	require.NotEmpty(t, diags)
	first := diags[0].(map[string]any)
	assert.Equal(t, "query", first["argument"])
	assert.Equal(t, "error", first["severity"])
	assert.NotEmpty(t, first["code"])
	assert.Contains(t, first, "start", "the place of the error is in the answer")

	broken := mcpJSON[map[string]any](t, session, "validate_query", map[string]any{"source": source, "query": "body = = ="})
	assert.Equal(t, false, broken["valid"])

	absent, isError := mcpCall(t, session, "validate_query", map[string]any{"source": "no-such-source", "query": "a=1"})
	assert.True(t, isError)
	assert.Contains(t, absent, "There is no source with this slug")

	admin := f.adminSession(t)
	invalid, isError := mcpCall(t, admin, "list_column_keys", map[string]any{"source": source, "column": "body", "query": "no_such_column=1"})
	assert.True(t, isError)
	assert.NotContains(t, invalid, "internal error")
	negative, isError := mcpCall(t, admin, "list_column_keys", map[string]any{"source": source, "column": "body", "sample_size": -1})
	assert.True(t, isError)
	assert.Contains(t, negative, "sample_size")
}
