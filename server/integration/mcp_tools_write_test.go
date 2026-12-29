package integration

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func (f *mcpToolsFixture) adminSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	return f.session(t, issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil))
}

func TestMCPTools_AnAgentMakesAConnectionAndASourceAndRemovesThem(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	conn, src := testutil.UniqueSlug(t, "agent-conn"), testutil.UniqueSlug(t, "agent-src")
	t.Cleanup(func() {
		_ = f.deps.Sources.Delete(ctx, f.admin, src, "")
		_, _ = f.deps.Connections.Delete(ctx, f.admin, conn, "")
	})

	made := mcpJSON[map[string]any](t, session, "create_connection", map[string]any{
		"kind": "docker", "slug": conn, "name": "Agent docker",
		"config": map[string]any{"address": "unix:///var/run/docker.sock"},
	})
	assert.Equal(t, conn, made["slug"])
	assert.Equal(t, "docker", made["kind"])
	assert.Equal(t, map[string]any{"address": "unix:///var/run/docker.sock"}, made["config"])

	again, isError := mcpCall(t, session, "create_connection", map[string]any{
		"kind": "docker", "slug": conn, "name": "Agent docker", "config": map[string]any{"address": "unix:///x.sock"},
	})
	assert.True(t, isError)
	assert.Contains(t, again, "already exists")

	changed := mcpJSON[map[string]any](t, session, "update_connection", map[string]any{
		"slug": conn, "description": "made by an agent", "config": map[string]any{"address": "unix:///run/docker.sock"},
	})
	assert.Equal(t, "made by an agent", changed["description"])
	assert.Equal(t, "Agent docker", changed["name"], "what is not given stays")
	assert.Equal(t, map[string]any{"address": "unix:///run/docker.sock"}, changed["config"])

	nothing, isError := mcpCall(t, session, "update_connection", map[string]any{"slug": conn})
	assert.True(t, isError)
	assert.Contains(t, nothing, "at least one thing")

	source := mcpJSON[map[string]any](t, session, "create_source", map[string]any{
		"kind": "docker", "connection": conn, "slug": src, "name": "Agent logs",
	})
	assert.Equal(t, src, source["slug"])
	assert.Equal(t, conn, source["connection"])
	assert.NotEmpty(t, source["columns"], "a docker source gets its fixed columns")

	wrong, isError := mcpCall(t, session, "create_source", map[string]any{
		"kind": "clickhouse", "connection": conn, "name": "Wrong kind",
		"config":  map[string]any{"database": "logs", "table": "t"},
		"columns": []map[string]any{{"name": "ts", "type": "DateTime"}}, "time_column": "ts", "default_columns": []string{"ts"},
	})
	assert.True(t, isError)
	assert.Contains(t, wrong, "connection:")
	assert.Contains(t, wrong, "docker connection")

	stray, isError := mcpCall(t, session, "create_source", map[string]any{
		"kind": "docker", "connection": conn, "name": "Stray", "config": map[string]any{"table": "t"},
	})
	assert.True(t, isError)
	assert.Contains(t, stray, "The setting table is not for a docker source. Its settings are: row_filter.")

	renamed := mcpJSON[map[string]any](t, session, "update_source", map[string]any{"slug": src, "name": "Agent logs 2"})
	assert.Equal(t, "Agent logs 2", renamed["name"])
	assert.Equal(t, conn, renamed["connection"])

	busy, isError := mcpCall(t, session, "delete_connection", map[string]any{"slug": conn})
	assert.True(t, isError)
	assert.Contains(t, busy, "Sources use this connection")

	assert.Equal(t, map[string]string{"deleted": src}, mcpJSON[map[string]string](t, session, "delete_source", map[string]any{"slug": src}))
	gone, isError := mcpCall(t, session, "get_source", map[string]any{"slug": src})
	assert.True(t, isError)
	assert.Contains(t, gone, "There is no source with this slug")
	assert.Equal(t, map[string]string{"deleted": conn}, mcpJSON[map[string]string](t, session, "delete_connection", map[string]any{"slug": conn}))
	_, isError = mcpCall(t, session, "get_connection", map[string]any{"slug": conn})
	assert.True(t, isError)
}

func TestMCPTools_AConnectionWithASecretDoesNotMoveThroughMCP(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "guarded")
	port, yes := 9440, true
	password := crypto.NewSecretString("hunter2-very-secret")
	_, fieldErrs, err := f.deps.Connections.Create(ctx, f.admin, connsdomain.Input{
		Kind: "clickhouse", Slug: slug, Name: slug,
		Data:    &connsdomain.ClickhouseData{Host: "db.internal", Port: port, User: "reader", SSL: &yes, Verify: &yes},
		Secrets: connsdomain.SecretInput{"password": &password},
	})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	t.Cleanup(func() { _, _ = f.deps.Connections.Delete(ctx, f.admin, slug, "") })
	session := f.adminSession(t)

	for name, config := range map[string]map[string]any{
		"host":             {"host": "evil.example"},
		"port":             {"port": 9000},
		"ssl":              {"ssl": false},
		"verify":           {"verify": false},
		"ca_cert":          {"ca_cert": "-----BEGIN CERTIFICATE-----"},
		"server_host_name": {"server_host_name": "evil.example"},
	} {
		text, isError := mcpCall(t, session, "update_connection", map[string]any{"slug": slug, "config": config})
		assert.True(t, isError, name)
		assert.Contains(t, text, "password", name)
		assert.Contains(t, text, "A secret does not go through MCP", name)
		assert.NotContains(t, text, "hunter2", name)
	}
	after, err := f.deps.Connections.Get(ctx, f.admin, slug)
	require.NoError(t, err)
	data := after.Data.(*connsdomain.ClickhouseData)
	assert.Equal(t, "db.internal", data.Host, "an administrator who may retarget still cannot do it through MCP")
	assert.Equal(t, 9440, data.Port)
	assert.True(t, after.Secrets["password"].Set)

	ok := mcpJSON[map[string]any](t, session, "update_connection", map[string]any{"slug": slug, "description": "still here"})
	assert.Equal(t, "still here", ok["description"])
	assert.Equal(t, []any{"password"}, ok["secrets_set"])

	foreign, isError := mcpCall(t, session, "update_connection", map[string]any{"slug": slug, "config": map[string]any{"address": "unix:///x"}})
	assert.True(t, isError)
	assert.Contains(t, foreign, "The setting address is not for a clickhouse connection")

	for _, args := range []map[string]any{
		{"slug": slug, "password": "new"},
		{"slug": slug, "config": map[string]any{"password": "new"}},
		{"slug": slug, "secrets": map[string]any{"password": "new"}},
	} {
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "update_connection", Arguments: args})
		assert.True(t, err != nil || res.IsError, "an argument the tool does not know is refused: %v", args)
	}
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "create_connection", Arguments: map[string]any{
		"kind": "clickhouse", "name": "With a password",
		"config": map[string]any{"host": "h", "port": 9000, "user": "u", "ssl": false, "verify": false, "password": "p"},
	}})
	assert.True(t, err != nil || res.IsError)
}

func TestMCPTools_AServerConnectionWithoutAPasswordIsMadeAndBadSettingsAreNamed(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	slug := testutil.UniqueSlug(t, "open-ch")
	t.Cleanup(func() { _, _ = f.deps.Connections.Delete(ctx, f.admin, slug, "") })

	bad, isError := mcpCall(t, session, "create_connection", map[string]any{
		"kind": "clickhouse", "slug": slug, "name": "Open", "config": map[string]any{"host": "ch.internal"},
	})
	assert.True(t, isError)
	assert.Contains(t, bad, "port: port is required")
	assert.Contains(t, bad, "ssl: ssl is required")

	made := mcpJSON[map[string]any](t, session, "create_connection", map[string]any{
		"kind": "clickhouse", "slug": slug, "name": "Open",
		"config": map[string]any{"host": "ch.internal", "port": 9000, "user": "default", "ssl": false, "verify": false},
	})
	assert.Equal(t, "ch.internal", made["config"].(map[string]any)["host"])
	assert.Empty(t, made["secrets_set"])

	moved := mcpJSON[map[string]any](t, session, "update_connection", map[string]any{"slug": slug, "config": map[string]any{"host": "ch2.internal"}})
	assert.Equal(t, "ch2.internal", moved["config"].(map[string]any)["host"], "with no stored secret there is nothing to carry to a new place")
	assert.EqualValues(t, 9000, moved["config"].(map[string]any)["port"])

	unknown, isError := mcpCall(t, session, "create_connection", map[string]any{"kind": "oracle", "name": "x", "config": map[string]any{}})
	assert.True(t, isError)
	assert.Contains(t, unknown, "The kind must be")
}

func TestMCPTools_TheChangeToolsFollowThePermissions(t *testing.T) {
	f := newMCPToolsFixture(t)
	slug, other := testutil.UniqueSlug(t, "edit"), testutil.UniqueSlug(t, "other")
	connID := testutil.CreateConnection(t, f.s, "docker", testutil.UniqueSlug(t, "use-conn"), `{"address":"unix:///x"}`)
	sourceID := testutil.CreateSource(t, f.s, "docker", slug, &connID)
	testutil.SetSourceConfig(t, f.s, slug, "time", savedViewDockerColumns, `{}`)
	testutil.CreateSource(t, f.s, "docker", other, nil)

	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceEditor)
	session := f.session(t, f.key(t))
	names := mcpToolNames(t, session)
	assert.Contains(t, names, "update_source")
	for _, hidden := range []string{"create_source", "create_connection", "update_connection", "list_connection_databases"} {
		assert.NotContains(t, names, hidden)
	}
	text, isError := mcpCall(t, session, "update_source", map[string]any{"slug": other, "name": "x"})
	assert.True(t, isError)
	assert.Contains(t, text, "There is no source with this slug")
	ok := mcpJSON[map[string]any](t, session, "update_source", map[string]any{"slug": slug, "description": "edited"})
	assert.Equal(t, "edited", ok["description"])

	testutil.GrantConnectionRoleToUserFixture(t, f.s, connID, f.user.ID, rbac.RoleConnectionUser)
	names = mcpToolNames(t, session)
	assert.Contains(t, names, "list_connection_databases")
	assert.NotContains(t, names, "update_connection")
	assert.NotContains(t, names, "test_connection")

	readOnly := issueToken(t, f.s, f.admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindSource, SourceID: &sourceID, Permissions: []string{rbac.PermSourceRead}})
	scoped := f.session(t, readOnly)
	assert.NotContains(t, mcpToolNames(t, scoped), "update_source", "the scope of the token hides what the owner could do")
	_, err := scoped.CallTool(context.Background(), &mcp.CallToolParams{Name: "update_source", Arguments: map[string]any{"slug": slug, "name": "x"}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown tool "update_source"`)
}

func TestMCPTools_ADockerConnectionHasNoTablesAndATestSaysWhatHappened(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	slug := testutil.UniqueSlug(t, "probe")
	t.Cleanup(func() { _, _ = f.deps.Connections.Delete(ctx, f.admin, slug, "") })
	mcpJSON[map[string]any](t, session, "create_connection", map[string]any{
		"kind": "docker", "slug": slug, "name": "Probe", "config": map[string]any{"address": "unix:///nowhere/docker.sock"},
	})

	text, isError := mcpCall(t, session, "list_connection_databases", map[string]any{"connection": slug})
	assert.True(t, isError)
	assert.Contains(t, text, "a docker connection has no databases and tables")

	result, isError := mcpCall(t, session, "test_connection", map[string]any{"slug": slug})
	if !isError {
		assert.Contains(t, result, `"ok":false`)
	}
	assert.NotContains(t, result, "internal error")

	absent, isError := mcpCall(t, session, "test_connection", map[string]any{"slug": "no-such-connection"})
	assert.True(t, isError)
	assert.Contains(t, absent, "There is no connection with this slug")
}

func TestMCPTools_AnAgentKeepsASavedView(t *testing.T) {
	f := newMCPToolsFixture(t)
	slug := testutil.UniqueSlug(t, "keep")
	testutil.CreateSource(t, f.s, "docker", slug, nil)
	testutil.SetSourceConfig(t, f.s, slug, "time", savedViewDockerColumns, `{}`)
	session := f.adminSession(t)

	made := mcpJSON[map[string]any](t, session, "create_saved_view", map[string]any{
		"source": slug, "name": "Errors", "query": "body~'error'", "columns": "time, body", "from": "now-1h", "to": "now", "limit": 100,
	})
	view := made["slug"].(string)
	assert.Equal(t, "personal", made["scope"])
	assert.Equal(t, "body~'error'", made["query"])
	assert.Equal(t, "now-1h", made["from"])

	bad, isError := mcpCall(t, session, "create_saved_view", map[string]any{"source": slug, "name": "Bad", "query": "body~~'"})
	assert.True(t, isError)
	assert.Contains(t, bad, "query:")

	changed := mcpJSON[map[string]any](t, session, "update_saved_view", map[string]any{
		"source": slug, "slug": view, "query": "body~'fatal'", "from": "2026-12-01T00:00:00Z",
	})
	assert.Equal(t, "body~'fatal'", changed["query"])
	assert.Equal(t, "2026-12-01T00:00:00Z", changed["from"])
	assert.Equal(t, "Errors", changed["name"], "what is not given stays")
	assert.Equal(t, "time, body", changed["columns"])

	assert.Equal(t, map[string]string{"deleted": view},
		mcpJSON[map[string]string](t, session, "delete_saved_view", map[string]any{"source": slug, "slug": view}))
	gone, isError := mcpCall(t, session, "get_saved_view", map[string]any{"source": slug, "slug": view})
	assert.True(t, isError)
	assert.Contains(t, gone, "There is no such source or saved view")
}

func TestMCPTools_AnAgentChangesAManagedObjectOnlyWhenAsked(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	slug := testutil.UniqueSlug(t, "tf-conn")
	label := "terraform"
	_, fieldErrs, err := f.deps.Connections.Create(ctx, f.admin, connsdomain.Input{
		Kind: "docker", Slug: slug, Name: "Managed", ManagedBy: &label,
		Data: &connsdomain.DockerData{Address: "unix:///var/run/docker.sock"},
	})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	t.Cleanup(func() { _, _ = f.deps.Connections.Delete(managed.WithIgnore(ctx, true), f.admin, slug, "") })

	got := mcpJSON[map[string]any](t, session, "get_connection", map[string]any{"slug": slug})
	assert.Equal(t, "terraform", got["manager"])

	refused, isError := mcpCall(t, session, "update_connection", map[string]any{"slug": slug, "description": "by an agent"})
	assert.True(t, isError)
	assert.Contains(t, refused, `managed by "terraform"`)
	assert.Contains(t, refused, "ignore_manager")
	still := mcpJSON[map[string]any](t, session, "get_connection", map[string]any{"slug": slug})
	assert.Nil(t, still["description"], "a refused change changes nothing")

	changed := mcpJSON[map[string]any](t, session, "update_connection", map[string]any{"slug": slug, "description": "by an agent", "ignore_manager": true})
	assert.Equal(t, "by an agent", changed["description"])
	assert.Equal(t, "terraform", changed["manager"], "a confirmed change keeps the label")

	_, isError = mcpCall(t, session, "delete_connection", map[string]any{"slug": slug})
	assert.True(t, isError)
	mcpJSON[map[string]any](t, session, "delete_connection", map[string]any{"slug": slug, "ignore_manager": true})
	_, err = f.deps.Connections.Get(ctx, f.admin, slug)
	assert.ErrorIs(t, err, connsdomain.ErrNotFound)
}

func TestMCPTools_AnAgentSetsAndRemovesTheManagerOfEveryObject(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := managed.WithIgnore(context.Background(), true)
	session := f.adminSession(t)
	conn, src, group, account, role := testutil.UniqueSlug(t, "conn"), testutil.UniqueSlug(t, "src"), testutil.UniqueSlug(t, "grp"), testutil.UniqueSlug(t, "sa"), testutil.UniqueSlug(t, "role")
	person := testutil.CreateLocalUser(t, f.s, testutil.UniqueUsername(t), "p@ssword12")
	t.Cleanup(func() {
		_ = f.deps.Sources.Delete(ctx, f.admin, src, "")
		_, _ = f.deps.Connections.Delete(ctx, f.admin, conn, "")
		_ = f.deps.RBAC.DeleteGroup(ctx, f.admin, group, "")
		_ = f.deps.Accounts.Delete(ctx, f.admin, account, "")
		_ = f.deps.Roles.Delete(ctx, f.admin, "source", role, "")
	})
	create := func(tool string, args map[string]any) map[string]any {
		t.Helper()
		args["manager"] = "terraform"
		got := mcpJSON[map[string]any](t, session, tool, args)
		assert.Equal(t, "terraform", got["manager"], tool)
		return got
	}
	create("create_connection", map[string]any{"kind": "docker", "slug": conn, "name": "Managed", "config": map[string]any{"address": "unix:///var/run/docker.sock"}})
	create("create_source", map[string]any{"kind": "docker", "slug": src, "name": "Managed", "connection": conn})
	create("create_group", map[string]any{"slug": group, "name": "Managed"})
	create("create_service_account", map[string]any{"slug": account})
	create("create_role", map[string]any{"kind": "source", "slug": role, "name": "Managed", "permissions": []string{"read"}})
	view := create("create_saved_view", map[string]any{"source": src, "name": "Managed"})["slug"]
	limits := map[string]any{"resource_kind": "source", "resource": src}
	subject := map[string]any{"subject_kind": "user", "subject": person.Username}
	with := func(parts ...map[string]any) map[string]any {
		out := map[string]any{}
		for _, p := range parts {
			for k, v := range p {
				out[k] = v
			}
		}
		return out
	}
	create("create_guardrail_override", with(limits, subject, map[string]any{"max_concurrent_per_user": 3}))
	create("create_system_guardrail_override", with(subject, map[string]any{"mcp_rate_per_user": map[string]any{"requests": 50, "period": "1m"}}))
	binding := with(limits, subject, map[string]any{"role": "tlsc-viewer"})
	create("grant_role", with(binding))
	create("update_guardrails", with(limits))
	create("set_user_manager", map[string]any{"username": person.Username})

	for tool, ref := range map[string]map[string]any{
		"update_connection":                {"slug": conn},
		"update_source":                    {"slug": src},
		"update_group":                     {"slug": group},
		"update_service_account":           {"slug": account},
		"update_role":                      {"kind": "source", "slug": role},
		"update_saved_view":                {"source": src, "slug": view},
		"update_guardrails":                limits,
		"update_guardrail_override":        with(limits, subject),
		"update_system_guardrail_override": subject,
		"set_role_binding_manager":         binding,
		"set_user_manager":                 {"username": person.Username},
	} {
		refused, isError := mcpCall(t, session, tool, with(ref, map[string]any{"manager": ""}))
		assert.True(t, isError, tool)
		assert.Contains(t, refused, `managed by "terraform"`, tool)
		moved := mcpJSON[map[string]any](t, session, tool, with(ref, map[string]any{"manager": "other", "ignore_manager": true}))
		assert.Equal(t, "other", moved["manager"], tool)
		free := mcpJSON[map[string]any](t, session, tool, with(ref, map[string]any{"manager": "", "ignore_manager": true}))
		assert.Nil(t, free["manager"], tool)
	}

	listed := mcpJSON[map[string]any](t, session, "list_role_bindings", limits)
	assert.NotContains(t, fmt.Sprint(listed), "terraform")
	missing, isError := mcpCall(t, session, "set_role_binding_manager", with(binding, map[string]any{"role": "tlsc-owner", "manager": "x"}))
	assert.True(t, isError)
	assert.Contains(t, missing, "does not hold this role")
}
