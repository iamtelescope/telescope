package integration

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type mcpItems struct {
	Items []map[string]any `json:"items"`
	Total int              `json:"total"`
}

func (l mcpItems) values(key string) []any {
	out := make([]any, 0, len(l.Items))
	for _, item := range l.Items {
		out = append(out, item[key])
	}
	return out
}

func TestMCPTools_AnAgentMakesARoleGivesItToAGroupAndTakesItBack(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	source := testutil.UniqueSlug(t, "shared")
	testutil.CreateSource(t, f.s, "docker", source, nil)
	role, group := testutil.UniqueSlug(t, "reader"), testutil.UniqueSlug(t, "team")
	t.Cleanup(func() {
		_ = f.deps.Roles.Delete(ctx, f.admin, rbac.RoleKindSource, role, "")
		_ = f.deps.RBAC.DeleteGroup(ctx, f.admin, group, "")
	})

	perms := mcpJSON[mcpItems](t, session, "list_permissions", map[string]any{"kind": "source"})
	assert.Contains(t, perms.values("name"), "read")
	assert.NotContains(t, perms.values("kind"), "global")

	made := mcpJSON[map[string]any](t, session, "create_role", map[string]any{
		"kind": "source", "slug": role, "name": "Reader", "permissions": []string{"read", "use"},
	})
	assert.Equal(t, role, made["slug"])
	assert.ElementsMatch(t, []any{"read", "use"}, made["permissions"])

	unknown, isError := mcpCall(t, session, "create_role", map[string]any{
		"kind": "source", "name": "Bad", "permissions": []string{"read", "fly"},
	})
	assert.True(t, isError)
	assert.Contains(t, unknown, "permissions:")

	builtin, isError := mcpCall(t, session, "update_role", map[string]any{"kind": "source", "slug": rbac.RoleSourceViewer, "name": "Mine"})
	assert.True(t, isError)
	assert.Contains(t, builtin, "built-in role")

	mcpJSON[map[string]any](t, session, "create_group", map[string]any{"slug": group, "name": "Team"})
	added := mcpJSON[map[string]any](t, session, "add_group_members", map[string]any{
		"slug": group, "members": []map[string]any{{"kind": "user", "name": f.user.Username}},
	})
	assert.EqualValues(t, 1, added["members"])
	members := mcpJSON[mcpItems](t, session, "list_group_members", map[string]any{"slug": group})
	assert.Equal(t, []any{f.user.Username}, members.values("name"))

	userSession := f.session(t, f.key(t))
	assert.NotContains(t, mcpToolNames(t, userSession), "list_sources")

	granted := mcpJSON[map[string]any](t, session, "grant_role", map[string]any{
		"resource_kind": "source", "resource": source, "subject_kind": "group", "subject": group, "role": role,
	})
	assert.Equal(t, role, granted["role"])
	assert.Contains(t, mcpToolNames(t, userSession), "list_sources", "the member of the group has the role at once")

	onSource := mcpJSON[mcpItems](t, session, "list_role_bindings", map[string]any{"resource_kind": "source", "resource": source})
	assert.Contains(t, onSource.values("subject"), group)
	ofGroup := mcpJSON[mcpItems](t, session, "list_role_bindings", map[string]any{"subject_kind": "group", "subject": group})
	require.Len(t, ofGroup.Items, 1)
	assert.Equal(t, "source", ofGroup.Items[0]["resource_kind"])
	assert.Equal(t, source, ofGroup.Items[0]["resource"])

	for name, args := range map[string]map[string]any{
		"no such role":     {"resource_kind": "source", "resource": source, "subject_kind": "group", "subject": group, "role": "no-such-role"},
		"no such subject":  {"resource_kind": "source", "resource": source, "subject_kind": "group", "subject": "no-such-group", "role": role},
		"no such source":   {"resource_kind": "source", "resource": "no-such-source", "subject_kind": "group", "subject": group, "role": role},
		"a bad kind":       {"resource_kind": "planet", "resource": source, "subject_kind": "group", "subject": group, "role": role},
		"global with name": {"resource_kind": "global", "resource": source, "subject_kind": "group", "subject": group, "role": rbac.RoleGlobalAuditor},
	} {
		text, isError := mcpCall(t, session, "grant_role", args)
		assert.True(t, isError, name)
		assert.NotContains(t, text, "internal error", name)
	}

	mcpJSON[map[string]any](t, session, "revoke_role", map[string]any{
		"resource_kind": "source", "resource": source, "subject_kind": "group", "subject": group, "role": role,
	})
	assert.NotContains(t, mcpToolNames(t, userSession), "list_sources", "the role is gone at once")

	assert.Equal(t, map[string]string{"deleted": role}, mcpJSON[map[string]string](t, session, "delete_role", map[string]any{"kind": "source", "slug": role}))
	assert.Equal(t, map[string]string{"deleted": group}, mcpJSON[map[string]string](t, session, "delete_group", map[string]any{"slug": group}))
}

func TestMCPTools_NobodyGivesMoreThanTheyHoldThroughMCP(t *testing.T) {
	f := newMCPToolsFixture(t)
	source := testutil.UniqueSlug(t, "owned")
	sourceID := testutil.CreateSource(t, f.s, "docker", source, nil)
	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceEditor)
	session := f.session(t, f.key(t))
	names := mcpToolNames(t, session)
	for _, hidden := range []string{"grant_role", "create_role", "list_users", "create_group", "set_user_active", "create_service_account"} {
		assert.NotContains(t, names, hidden)
	}

	require.NoError(t, f.s.GrantSourceRoleToUser(context.Background(), sourceID, f.user.ID, rbac.RoleSourceOwner))
	assert.Contains(t, mcpToolNames(t, session), "grant_role", "grant on one source opens the tool")

	global, isError := mcpCall(t, session, "grant_role", map[string]any{
		"resource_kind": "global", "subject_kind": "user", "subject": f.user.Username, "role": rbac.RoleGlobalAdmin,
	})
	assert.True(t, isError, "an owner of one source does not make themselves an administrator")
	assert.NotContains(t, global, "internal error")
	roles, err := f.deps.RBAC.GetUser(context.Background(), f.admin, f.user.Username)
	require.NoError(t, err)
	assert.NotContains(t, roles.Roles, rbac.RoleGlobalAdmin)

	other := testutil.UniqueSlug(t, "foreign")
	testutil.CreateSource(t, f.s, "docker", other, nil)
	foreign, isError := mcpCall(t, session, "grant_role", map[string]any{
		"resource_kind": "source", "resource": other, "subject_kind": "user", "subject": f.user.Username, "role": rbac.RoleSourceViewer,
	})
	assert.True(t, isError)
	assert.Contains(t, foreign, "There is no source with this slug")
}

func TestMCPTools_UsersAreReadAndDisabledButNeverMade(t *testing.T) {
	f := newMCPToolsFixture(t)
	session := f.adminSession(t)
	names := mcpToolNames(t, session)
	for _, absent := range []string{"create_user", "regenerate_invite", "create_token", "create_key", "create_service_account_token", "create_service_account_key"} {
		assert.NotContains(t, names, absent, "a tool that would return a secret does not exist")
	}

	got := mcpJSON[map[string]any](t, session, "get_user", map[string]any{"username": f.user.Username})
	assert.Equal(t, f.user.Username, got["username"])
	assert.Equal(t, true, got["active"])
	list := mcpJSON[mcpItems](t, session, "list_users", map[string]any{"filter": "username='" + f.user.Username + "'"})
	assert.Equal(t, []any{f.user.Username}, list.values("username"))

	key := f.key(t)
	off := mcpJSON[map[string]any](t, session, "set_user_active", map[string]any{"username": f.user.Username, "active": false})
	assert.Equal(t, false, off["active"])
	resp, _ := f.post(t, key, nil)
	assert.Equal(t, 401, resp.StatusCode, "the key of a disabled user does not open MCP")
	mcpJSON[map[string]any](t, session, "set_user_active", map[string]any{"username": f.user.Username, "active": true})
	resp, _ = f.post(t, key, nil)
	assert.Equal(t, 200, resp.StatusCode)

	self, isError := mcpCall(t, session, "set_user_active", map[string]any{"username": f.admin.Username, "active": false})
	assert.True(t, isError)
	assert.Contains(t, self, "their own account")
}

func TestMCPTools_ServiceAccountsAndKeysWithoutASecret(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	slug := testutil.UniqueSlug(t, "robot")
	t.Cleanup(func() { _ = f.deps.Accounts.Delete(ctx, f.admin, slug, "") })

	made := mcpJSON[map[string]any](t, session, "create_service_account", map[string]any{"slug": slug, "description": "made by an agent"})
	assert.Equal(t, slug, made["slug"])
	assert.Equal(t, true, made["active"])

	issued, fieldErrs, err := f.deps.Accounts.CreateToken(ctx, f.admin, slug, tokensdomain.CreateInput{Name: "Robot key", Mode: tokensdomain.ModeFull})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	require.NotEmpty(t, issued.Secret)

	text, isError := mcpCall(t, session, "list_service_account_keys", map[string]any{"service_account": slug})
	require.False(t, isError, text)
	assert.Contains(t, text, issued.Slug)
	assert.NotContains(t, text, issued.Secret)
	assert.NotContains(t, text, "tlsc_")

	off := mcpJSON[map[string]any](t, session, "update_service_account", map[string]any{"slug": slug, "active": false})
	assert.Equal(t, false, off["active"])
	assert.Equal(t, "made by an agent", off["description"], "what is not given stays")
	resp, _ := f.post(t, issued.Secret, nil)
	assert.Equal(t, 401, resp.StatusCode)
	mcpJSON[map[string]any](t, session, "update_service_account", map[string]any{"slug": slug, "active": true})

	assert.Equal(t, map[string]string{"deleted": issued.Slug},
		mcpJSON[map[string]string](t, session, "delete_service_account_key", map[string]any{"service_account": slug, "slug": issued.Slug}))
	resp, _ = f.post(t, issued.Secret, nil)
	assert.Equal(t, 401, resp.StatusCode, "a deleted key is dead")

	mine, fieldErrs, err := f.deps.Tokens.Create(ctx, f.admin, tokensdomain.CreateInput{Name: "Mine", Mode: tokensdomain.ModeFull})
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	keys, isError := mcpCall(t, session, "list_keys", map[string]any{"limit": 200})
	require.False(t, isError, keys)
	assert.Contains(t, keys, mine.Slug)
	assert.NotContains(t, keys, mine.Secret)
	mcpJSON[map[string]string](t, session, "delete_key", map[string]any{"slug": mine.Slug})
	gone, isError := mcpCall(t, session, "delete_key", map[string]any{"slug": mine.Slug})
	assert.True(t, isError)
	assert.Contains(t, gone, "There is no key with this slug")
	_, err = session.ListTools(ctx, nil)
	require.NoError(t, err, "the key of this session is another key and still works")

	scopes := mcpJSON[mcpItems](t, session, "list_key_permissions", map[string]any{"kind": "source"})
	assert.Contains(t, scopes.values("name"), "read")

	mcpJSON[map[string]string](t, session, "delete_service_account", map[string]any{"slug": slug})
	absent, isError := mcpCall(t, session, "get_service_account", map[string]any{"slug": slug})
	assert.True(t, isError)
	assert.Contains(t, absent, "There is no such service account")

	plain := f.session(t, issueToken(t, f.s, f.user.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermUseMCP}}))
	_, err = plain.CallTool(ctx, &mcp.CallToolParams{Name: "list_keys", Arguments: map[string]any{}})
	require.Error(t, err, "a scope without manage_own_tokens does not list the keys of its owner")
}
