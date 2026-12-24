package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/crypto"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	savedviewsdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/mcpapi/tools"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type mcpToolsFixture struct {
	*mcpFixture
	deps tools.Deps
}

func newMCPToolsFixture(t *testing.T) *mcpToolsFixture {
	t.Helper()
	s := requireStore(t)
	rec := testutil.AuditRecorder()
	secrets := testutil.NewSecrets(t)
	deps := tools.Deps{
		Users:       usersdomain.NewService(s, rec),
		Sources:     sourcesdomain.NewService(s, secrets, guardrails.NewService(s, rec), rec),
		Connections: connsdomain.NewService(s, secrets, rec),
		Services:    servicesdomain.NewService(s, secrets, rec),
		SavedViews:  savedviewsdomain.NewService(s, savedviewsdomain.Options{Audit: rec}),
		Guardrails:  guardrails.NewService(s, rec),
		Tokens:      tokensdomain.NewService(s, rec),
		RBAC:        rbacdomain.NewService(s, rec),
		Roles:       rolesdomain.NewService(s, rec),
		Accounts:    sadomain.NewService(s, tokensdomain.NewService(s, rec), rec),
		Settings:    settingsdomain.NewService(s, rec),
		Audit:       auditlog.NewService(s),
		Query:       querydomain.NewService(sourcesdomain.NewService(s, secrets, guardrails.NewService(s, rec), rec), savedviewsdomain.NewService(s, savedviewsdomain.Options{Audit: rec})),
		PublicURL:   "https://telescope.test/",
		Version:     "1.2.3",
		Commit:      "abc",
	}
	f := &mcpToolsFixture{}
	f.mcpFixture = newMCPFixtureWith(t, func(base *oauthFixture, o *mcpapi.Options) {
		deps.OAuth = base.svc
		o.Tools = tools.All(deps)
		o.PrepareTools = tools.Prepare(deps)
	})
	deps.OAuth = f.svc
	f.deps = deps
	return f
}

var mcpAllTools = []string{
	"whoami", "get_version", "revoke_current_token",
	"list_sources", "get_source", "create_source", "update_source", "delete_source",
	"list_saved_views", "get_saved_view", "create_saved_view", "update_saved_view", "delete_saved_view",
	"get_quota",
	"list_connections", "get_connection", "create_connection", "update_connection", "delete_connection", "test_connection",
	"list_connection_databases", "list_connection_tables", "get_connection_table",
	"list_roles", "get_role", "list_permissions", "create_role", "update_role", "delete_role",
	"list_groups", "get_group", "list_group_members", "create_group", "update_group", "delete_group",
	"add_group_members", "remove_group_members",
	"list_role_bindings", "grant_role", "revoke_role", "set_role_binding_manager",
	"list_users", "get_user", "set_user_active", "set_user_manager",
	"list_service_accounts", "get_service_account", "create_service_account", "update_service_account", "delete_service_account",
	"list_service_account_keys", "delete_service_account_key",
	"list_keys", "delete_key", "list_key_permissions",
	"get_guardrails", "update_guardrails", "list_guardrail_usage",
	"list_guardrail_overrides", "get_guardrail_override", "create_guardrail_override", "update_guardrail_override", "delete_guardrail_override",
	"get_system_quota", "get_system_guardrails", "update_system_guardrails",
	"list_system_guardrail_overrides", "get_system_guardrail_override", "create_system_guardrail_override",
	"update_system_guardrail_override", "delete_system_guardrail_override",
	"get_system_settings", "update_system_settings",
	"list_audit_events",
	"get_flyql_reference", "validate_query", "list_column_keys", "list_scope_values", "list_kubernetes_scope", "query_logs", "count_logs", "list_facets",
}

var mcpToolsForEveryone = []string{"whoami", "get_version", "revoke_current_token", "get_system_quota"}

var mcpSourceReaderTools = []string{
	"whoami", "get_version", "revoke_current_token", "get_system_quota", "list_sources", "get_source", "get_quota", "get_guardrails",
	"list_saved_views", "get_saved_view", "create_saved_view", "update_saved_view", "delete_saved_view",
	"get_flyql_reference", "validate_query",
}

var mcpOwnKeyTools = []string{"list_keys", "delete_key", "list_key_permissions", "list_audit_events"}

func withOwnKeys(names []string) []string {
	return append(append([]string{}, names...), mcpOwnKeyTools...)
}

var mcpSourceReadOnlyTools = []string{
	"whoami", "get_version", "revoke_current_token", "get_system_quota",
	"list_sources", "get_source", "get_quota", "get_guardrails", "list_saved_views", "get_saved_view",
	"get_flyql_reference", "validate_query",
}

func mcpToolNames(t *testing.T, session *mcp.ClientSession) []string {
	t.Helper()
	res, err := session.ListTools(context.Background(), nil)
	require.NoError(t, err)
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func mcpCall(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err, name)
	require.Len(t, res.Content, 1)
	text, ok := res.Content[0].(*mcp.TextContent)
	require.True(t, ok)
	return text.Text, res.IsError
}

func mcpJSON[T any](t *testing.T, session *mcp.ClientSession, name string, args map[string]any) T {
	t.Helper()
	text, isError := mcpCall(t, session, name, args)
	require.False(t, isError, text)
	var out T
	require.NoError(t, json.Unmarshal([]byte(text), &out), text)
	return out
}

type mcpSourceList struct {
	Items []struct {
		Slug        string   `json:"slug"`
		Kind        string   `json:"kind"`
		Permissions []string `json:"permissions"`
		Columns     []any    `json:"columns"`
	} `json:"items"`
	Total      int  `json:"total"`
	NextOffset *int `json:"next_offset"`
}

func (l mcpSourceList) slugs() []string {
	out := make([]string, 0, len(l.Items))
	for _, i := range l.Items {
		out = append(out, i.Slug)
	}
	return out
}

func TestMCPTools_ACallerWithNoAccessSeesOnlyTheToolsForEveryone(t *testing.T) {
	f := newMCPToolsFixture(t)
	testutil.CreateSource(t, f.s, "docker", testutil.UniqueSlug(t, "src"), nil)
	session := f.session(t, f.key(t))

	assert.ElementsMatch(t, withOwnKeys(mcpToolsForEveryone), mcpToolNames(t, session),
		"a user with no role still manages their own keys")

	_, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_sources", Arguments: map[string]any{}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), `unknown tool "list_sources"`)

	version := mcpJSON[map[string]string](t, session, "get_version", nil)
	assert.Equal(t, map[string]string{"version": "1.2.3", "commit": "abc"}, version)
}

func TestMCPTools_ARoleOnOneSourceOpensTheSourceToolsAndOnlyThatSource(t *testing.T) {
	f := newMCPToolsFixture(t)
	mine, other := testutil.UniqueSlug(t, "mine"), testutil.UniqueSlug(t, "other")
	mineID := testutil.CreateSource(t, f.s, "docker", mine, nil)
	testutil.CreateSource(t, f.s, "docker", other, nil)
	testutil.GrantSourceRoleToUserFixture(t, f.s, mineID, f.user.ID, rbac.RoleSourceViewer)
	session := f.session(t, f.key(t))

	assert.ElementsMatch(t, withOwnKeys(mcpSourceReaderTools), mcpToolNames(t, session))

	list := mcpJSON[mcpSourceList](t, session, "list_sources", nil)
	assert.Equal(t, []string{mine}, list.slugs())
	assert.Equal(t, 1, list.Total)
	assert.Nil(t, list.NextOffset)
	assert.Contains(t, list.Items[0].Permissions, rbac.PermSourceRead)
	assert.Empty(t, list.Items[0].Columns, "the list carries no columns")

	got := mcpJSON[map[string]any](t, session, "get_source", map[string]any{"slug": mine})
	assert.Equal(t, mine, got["slug"])
	assert.Equal(t, "docker", got["kind"])
	assert.NotEmpty(t, got["columns"])

	hidden, isError := mcpCall(t, session, "get_source", map[string]any{"slug": other})
	absent, _ := mcpCall(t, session, "get_source", map[string]any{"slug": "no-such-source"})
	assert.True(t, isError)
	assert.Equal(t, absent, hidden, "a source out of reach answers as one that does not exist")
	assert.Contains(t, hidden, "There is no source with this slug")

	who := mcpJSON[struct {
		Name        string              `json:"name"`
		Permissions map[string][]string `json:"permissions"`
	}](t, session, "whoami", nil)
	assert.Equal(t, f.user.Username, who.Name)
	assert.Contains(t, who.Permissions["source"], rbac.PermSourceRead)
	assert.NotContains(t, who.Permissions["source"], rbac.PermSourceEdit)
	assert.Empty(t, who.Permissions["connection"])
}

func TestMCPTools_ARoleHeldThroughAGroupCounts(t *testing.T) {
	f := newMCPToolsFixture(t)
	groupID := testutil.CreateGroup(t, f.s, testutil.UniqueSlug(t, "grp"))
	testutil.AddUserToGroup(t, f.s, f.user.ID, groupID)
	session := f.session(t, f.key(t))
	assert.NotContains(t, mcpToolNames(t, session), "list_sources")

	slug := testutil.UniqueSlug(t, "grp-src")
	sourceID := testutil.CreateSource(t, f.s, "docker", slug, nil)
	require.NoError(t, f.s.GrantSourceRoleToGroup(context.Background(), sourceID, groupID, rbac.RoleSourceUser))
	assert.Contains(t, mcpToolNames(t, session), "list_sources", "a role on one source, held by a group, is enough")
	assert.Equal(t, []string{slug}, mcpJSON[mcpSourceList](t, session, "list_sources", map[string]any{"access": "use"}).slugs())
}

func TestMCPTools_TheScopeOfTheTokenNarrowsTheList(t *testing.T) {
	f := newMCPToolsFixture(t)
	a, b := testutil.UniqueSlug(t, "a"), testutil.UniqueSlug(t, "b")
	aID := testutil.CreateSource(t, f.s, "docker", a, nil)
	testutil.CreateSource(t, f.s, "docker", b, nil)

	full := issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil)
	assert.Subset(t, mcpJSON[mcpSourceList](t, f.session(t, full), "list_sources", map[string]any{"limit": 200}).slugs(), []string{a, b})

	one := issueToken(t, f.s, f.admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindSource, SourceID: &aID, Permissions: []string{rbac.PermSourceRead}})
	session := f.session(t, one)
	assert.ElementsMatch(t, mcpSourceReadOnlyTools, mcpToolNames(t, session), "a scope with read alone keeps no saved view")
	assert.Equal(t, []string{a}, mcpJSON[mcpSourceList](t, session, "list_sources", nil).slugs())
	_, isError := mcpCall(t, session, "get_source", map[string]any{"slug": b})
	assert.True(t, isError)

	global := issueToken(t, f.s, f.admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermGlobalReadUser}})
	assert.ElementsMatch(t, append([]string{"list_users", "get_user", "list_audit_events"}, mcpToolsForEveryone...), mcpToolNames(t, f.session(t, global)),
		"a scope with one global permission opens the tools of that permission and no other, whatever the owner holds")
}

func TestMCPTools_ListSourcesPagesAndRefusesBadArguments(t *testing.T) {
	f := newMCPToolsFixture(t)
	prefix := testutil.UniqueSlug(t, "pg")
	for _, suffix := range []string{"-1", "-2", "-3"} {
		testutil.CreateSource(t, f.s, "docker", prefix+suffix, nil)
	}
	session := f.session(t, issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil))
	filter := "slug~'^" + prefix + "'"

	first := mcpJSON[mcpSourceList](t, session, "list_sources", map[string]any{"filter": filter, "order_by": "slug", "limit": 2})
	assert.Equal(t, []string{prefix + "-1", prefix + "-2"}, first.slugs())
	assert.Equal(t, 3, first.Total)
	require.NotNil(t, first.NextOffset)
	second := mcpJSON[mcpSourceList](t, session, "list_sources", map[string]any{"filter": filter, "order_by": "slug", "limit": 2, "offset": *first.NextOffset})
	assert.Equal(t, []string{prefix + "-3"}, second.slugs())
	assert.Nil(t, second.NextOffset)

	for name, args := range map[string]map[string]any{
		"a limit over the maximum": {"limit": 201},
		"an unknown access":        {"access": "edit"},
		"a filter on no field":     {"filter": "password='x'"},
		"a broken filter":          {"filter": "slug=a and ("},
		"an unknown order":         {"order_by": "secret"},
	} {
		text, isError := mcpCall(t, session, "list_sources", args)
		assert.True(t, isError, name)
		assert.NotContains(t, text, "internal error", name)
		assert.NotEqual(t, "The tool failed because of an internal error. Try again later.", text, name)
	}
}

func TestMCPTools_AConnectionIsReadWithoutItsSecrets(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "ch")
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

	session := f.session(t, issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil))
	assert.ElementsMatch(t, mcpAllTools, mcpToolNames(t, session))

	text, isError := mcpCall(t, session, "get_connection", map[string]any{"slug": slug})
	require.False(t, isError, text)
	assert.NotContains(t, text, "hunter2")
	var got struct {
		Kind       string         `json:"kind"`
		Config     map[string]any `json:"config"`
		SecretsSet []string       `json:"secrets_set"`
	}
	require.NoError(t, json.Unmarshal([]byte(text), &got))
	assert.Equal(t, "clickhouse", got.Kind)
	assert.Equal(t, "db.internal", got.Config["host"])
	assert.Equal(t, "reader", got.Config["user"])
	assert.Equal(t, []string{"password"}, got.SecretsSet)

	list, isError := mcpCall(t, session, "list_connections", map[string]any{"filter": "slug='" + slug + "'"})
	require.False(t, isError, list)
	assert.Contains(t, list, slug)
	assert.NotContains(t, list, "hunter2")
	assert.NotContains(t, list, "db.internal", "the list carries no settings")

	plain := f.session(t, f.key(t))
	assert.NotContains(t, mcpToolNames(t, plain), "get_connection")
}

func TestMCPTools_SavedViewsOfASource(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	slug := testutil.UniqueSlug(t, "views")
	testutil.CreateSource(t, f.s, "docker", slug, nil)
	testutil.SetSourceConfig(t, f.s, slug, "time", savedViewDockerColumns, `{}`)
	columns := "time, body"
	view, fieldErrs, err := f.deps.SavedViews.Create(ctx, f.admin, slug, savedviewsdomain.CreateInput{
		Scope: savedviewsdomain.ScopePersonal, Name: "Errors",
		Data: savedviewsdomain.Data{Columns: &columns, Query: "body~'error'", From: savedviewsdomain.TimePoint{Relative: "now-15m"}, To: savedviewsdomain.TimePoint{Relative: "now"}, Limit: 100},
	})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)

	session := f.session(t, issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil))
	list := mcpJSON[struct {
		Items []struct {
			Slug  string `json:"slug"`
			Name  string `json:"name"`
			Query string `json:"query"`
		} `json:"items"`
		Total int `json:"total"`
	}](t, session, "list_saved_views", map[string]any{"source": slug})
	require.Len(t, list.Items, 1)
	assert.Equal(t, view.Slug, list.Items[0].Slug)
	assert.Empty(t, list.Items[0].Query, "the list carries no query")

	got := mcpJSON[map[string]any](t, session, "get_saved_view", map[string]any{"source": slug, "slug": view.Slug})
	assert.Equal(t, "Errors", got["name"])
	assert.Equal(t, "body~'error'", got["query"])
	assert.Equal(t, "time, body", got["columns"])
	assert.Equal(t, "now-15m", got["from"])
	assert.Equal(t, f.admin.Username, got["owner"])

	for name, args := range map[string]map[string]any{
		"a view that is not there":   {"source": slug, "slug": "nothing"},
		"a source that is not there": {"source": "nothing", "slug": view.Slug},
	} {
		text, isError := mcpCall(t, session, "get_saved_view", args)
		assert.True(t, isError, name)
		assert.Contains(t, text, "There is no such source or saved view", name)
	}

	other := f.session(t, f.key(t))
	assert.NotContains(t, mcpToolNames(t, other), "list_saved_views")
}

func TestMCPTools_TheQuotaOfASource(t *testing.T) {
	f := newMCPToolsFixture(t)
	slug := testutil.UniqueSlug(t, "quota")
	connID := testutil.CreateConnection(t, f.s, "docker", testutil.UniqueSlug(t, "quota-conn"), `{}`)
	sourceID := testutil.CreateSource(t, f.s, "docker", slug, &connID)
	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceUser)
	session := f.session(t, f.key(t))
	require.Contains(t, mcpToolNames(t, session), "get_quota")

	quota := mcpJSON[struct {
		Timeout  string `json:"timeout"`
		Counters []struct {
			Counter string `json:"counter"`
			Limit   int    `json:"limit"`
		} `json:"counters"`
	}](t, session, "get_quota", map[string]any{"source": slug})
	assert.NotEmpty(t, quota.Timeout)
	assert.NotEmpty(t, quota.Counters)

	text, isError := mcpCall(t, session, "get_quota", map[string]any{"source": "no-such-source"})
	assert.True(t, isError)
	assert.Contains(t, text, "There is no such source")
}

func TestMCPTools_AConnectionRevokesItselfAndOnlyItself(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()

	key, other := f.key(t), f.key(t)
	session := f.session(t, key)
	revoked := mcpJSON[map[string]string](t, session, "revoke_current_token", nil)
	assert.NotEmpty(t, revoked["revoked"])
	_, err := session.ListTools(ctx, nil)
	require.Error(t, err, "the revoked key no longer opens /mcp")
	resp, _ := f.post(t, key, nil)
	assert.Equal(t, 401, resp.StatusCode)
	resp, _ = f.post(t, other, nil)
	assert.Equal(t, 200, resp.StatusCode, "another key of the same user is not touched")

	tokens := f.connect(t, nil)
	oauth := f.session(t, tokens.AccessToken)
	mcpJSON[map[string]string](t, oauth, "revoke_current_token", nil)
	resp, _ = f.post(t, tokens.AccessToken, nil)
	assert.Equal(t, 401, resp.StatusCode)
	_, err = f.refresh(tokens.RefreshToken)
	require.Error(t, err, "the refresh token of a revoked connection is dead too")

	scoped := issueToken(t, f.s, f.user.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermUseMCP}})
	mcpJSON[map[string]string](t, f.session(t, scoped), "revoke_current_token", nil)
	resp, _ = f.post(t, scoped, nil)
	assert.Equal(t, 401, resp.StatusCode, "a token whose scope has no manage_own_tokens still revokes itself")
}

func TestMCPTools_ALateRevokeDoesNotTouchTheKeyThatTookItsSlug(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()

	oldSecret := issueToken(t, f.s, f.admin.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermUseMCP}})
	old, err := f.s.GetAPITokenAuth(ctx, common.HashSecret(oldSecret))
	require.NoError(t, err)
	require.Nil(t, old.Token.LastUsedAt)

	body := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"revoke_current_token","arguments":{},` +
		`"_meta":{"io.modelcontextprotocol/protocolVersion":"` + mcpapi.ProtocolVersion + `",` +
		`"io.modelcontextprotocol/clientInfo":{"name":"slow","version":"1"},"io.modelcontextprotocol/clientCapabilities":{}}}}`
	addr := strings.TrimPrefix(f.srv.URL, "http://")
	conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	_, err = fmt.Fprintf(conn, "POST /mcp HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\n"+
		"Accept: application/json, text/event-stream\r\nAuthorization: Bearer %s\r\nMCP-Protocol-Version: %s\r\n"+
		"Mcp-Method: tools/call\r\nMcp-Name: revoke_current_token\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		addr, oldSecret, mcpapi.ProtocolVersion, len(body))
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		var touched bool
		err := pool(t, f.s).Pool().QueryRow(ctx,
			`SELECT last_used_at IS NOT NULL FROM api_tokens WHERE id = $1`, old.Token.ID).Scan(&touched)
		return err == nil && touched
	}, 2*time.Second, 10*time.Millisecond, "the request is authenticated before its body arrives")

	require.NoError(t, f.deps.Tokens.DeleteOneForUser(ctx, f.admin, old.Token.Slug, ""))
	replacement, fields, err := f.deps.Tokens.Create(ctx, f.admin, tokensdomain.CreateInput{
		Slug: old.Token.Slug, Name: "The replacement", Mode: tokensdomain.ModeFull,
	})
	require.NoError(t, err)
	require.Empty(t, fields)
	require.NotEqual(t, old.Token.ID, replacement.ID)

	_, err = io.WriteString(conn, body)
	require.NoError(t, err)
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	require.NoError(t, err)
	raw, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, 200, response.StatusCode, string(raw))

	var answer struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	require.NoError(t, json.Unmarshal(raw, &answer), string(raw))
	require.True(t, answer.Result.IsError, string(raw))
	require.Len(t, answer.Result.Content, 1)
	assert.Equal(t, "This token is already revoked.", answer.Result.Content[0].Text)

	_, err = auth.AuthenticateAPIToken(ctx, f.s, testutil.SilentLogger(), replacement.Secret)
	require.NoError(t, err, "the key that took the slug is a different key and stays")
}
