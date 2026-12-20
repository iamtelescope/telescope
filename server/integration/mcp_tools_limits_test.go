package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestMCPTools_AnAgentTunesTheGuardrailsOfASource(t *testing.T) {
	f := newMCPToolsFixture(t)
	session := f.adminSession(t)
	source := testutil.UniqueSlug(t, "limited")
	connID := testutil.CreateConnection(t, f.s, "docker", testutil.UniqueSlug(t, "limited-conn"), `{}`)
	testutil.CreateSource(t, f.s, "docker", source, &connID)
	on := map[string]any{"resource_kind": "source", "resource": source}
	with := func(extra map[string]any) map[string]any {
		out := map[string]any{}
		for k, v := range on {
			out[k] = v
		}
		for k, v := range extra {
			out[k] = v
		}
		return out
	}

	before := mcpJSON[map[string]any](t, session, "get_guardrails", on)
	assert.NotEmpty(t, before["timeout"])
	assert.NotContains(t, before, "rate")

	changed := mcpJSON[map[string]any](t, session, "update_guardrails", with(map[string]any{
		"rate": map[string]any{"requests": 30, "period": "1m"}, "timeout": "45s", "max_time_range": "24h",
	}))
	assert.Equal(t, map[string]any{"requests": float64(30), "period": "1m0s"}, changed["rate"])
	assert.Equal(t, "45s", changed["timeout"])
	assert.Equal(t, "24h0m0s", changed["max_time_range"])

	quota := mcpJSON[map[string]any](t, session, "get_quota", map[string]any{"source": source})
	assert.Equal(t, "45s", quota["timeout"], "the new limit applies to this connection at once")

	cleared := mcpJSON[map[string]any](t, session, "update_guardrails", with(map[string]any{"clear": []string{"rate"}}))
	assert.NotContains(t, cleared, "rate")
	assert.Equal(t, "45s", cleared["timeout"], "what is not given stays")

	for name, args := range map[string]map[string]any{
		"nothing to change":       on,
		"a bad time span":         with(map[string]any{"timeout": "soon"}),
		"given and cleared":       with(map[string]any{"timeout": "10s", "clear": []string{"timeout"}}),
		"the timeout stays":       with(map[string]any{"clear": []string{"timeout"}}),
		"a value out of range":    with(map[string]any{"timeout": "100h"}),
		"a kind with no limits":   {"resource_kind": "system", "resource": source, "timeout": "10s"},
		"a source that is absent": {"resource_kind": "source", "resource": "no-such-source", "timeout": "10s"},
	} {
		text, isError := mcpCall(t, session, "update_guardrails", args)
		assert.True(t, isError, name)
		assert.NotContains(t, text, "internal error", name)
	}

	subject := map[string]any{"subject_kind": "user", "subject": f.user.Username}
	made := mcpJSON[map[string]any](t, session, "create_guardrail_override", with(map[string]any{
		"subject_kind": "user", "subject": f.user.Username, "timeout": "2m", "bypass_shared": true,
	}))
	assert.Equal(t, "2m0s", made["timeout"])
	assert.Equal(t, true, made["bypass_shared"])
	twice, isError := mcpCall(t, session, "create_guardrail_override", with(map[string]any{
		"subject_kind": "user", "subject": f.user.Username, "timeout": "2m",
	}))
	assert.True(t, isError)
	assert.Contains(t, twice, "already has an override")

	onSource := mcpJSON[mcpItems](t, session, "list_guardrail_overrides", on)
	assert.Equal(t, []any{f.user.Username}, onSource.values("subject"))
	ofUser := mcpJSON[mcpItems](t, session, "list_guardrail_overrides", subject)
	require.Len(t, ofUser.Items, 1)
	assert.Equal(t, map[string]any{"kind": "source", "name": source}, ofUser.Items[0]["resource"])

	updated := mcpJSON[map[string]any](t, session, "update_guardrail_override", with(map[string]any{
		"subject_kind": "user", "subject": f.user.Username, "clear": []string{"timeout"}, "max_concurrent_per_user": 3,
	}))
	assert.NotContains(t, updated, "timeout")
	assert.EqualValues(t, 3, updated["max_concurrent_per_user"])
	assert.Equal(t, true, updated["bypass_shared"])

	got := mcpJSON[map[string]any](t, session, "get_guardrail_override", with(subject))
	assert.EqualValues(t, 3, got["max_concurrent_per_user"])
	mcpJSON[map[string]any](t, session, "delete_guardrail_override", with(subject))
	gone, isError := mcpCall(t, session, "get_guardrail_override", with(subject))
	assert.True(t, isError)
	assert.Contains(t, gone, "There is no such")

	usage, isError := mcpCall(t, session, "list_guardrail_usage", map[string]any{"resource_kind": "source", "resource": source})
	assert.False(t, isError, usage)
}

func TestMCPTools_GuardrailToolsFollowPermissions(t *testing.T) {
	f := newMCPToolsFixture(t)
	source := testutil.UniqueSlug(t, "viewed")
	sourceID := testutil.CreateSource(t, f.s, "docker", source, nil)
	testutil.GrantSourceRoleToUserFixture(t, f.s, sourceID, f.user.ID, rbac.RoleSourceViewer)
	session := f.session(t, f.key(t))
	names := mcpToolNames(t, session)
	assert.Contains(t, names, "get_guardrails")
	assert.Contains(t, names, "get_system_quota")
	for _, hidden := range []string{
		"update_guardrails", "create_guardrail_override", "list_guardrail_overrides", "list_guardrail_usage",
		"get_system_guardrails", "update_system_guardrails", "create_system_guardrail_override",
		"get_system_settings", "update_system_settings",
	} {
		assert.NotContains(t, names, hidden)
	}
	seen := mcpJSON[map[string]any](t, session, "get_guardrails", map[string]any{"resource_kind": "source", "resource": source})
	assert.NotEmpty(t, seen["timeout"])

	require.NoError(t, f.s.GrantSourceRoleToUser(context.Background(), sourceID, f.user.ID, rbac.RoleSourceOwner))
	names = mcpToolNames(t, session)
	assert.Contains(t, names, "update_guardrails", "manage_guardrails on one source opens the tool")
	assert.NotContains(t, names, "update_system_guardrails")

	other := testutil.UniqueSlug(t, "foreign")
	testutil.CreateSource(t, f.s, "docker", other, nil)
	foreign, isError := mcpCall(t, session, "update_guardrails", map[string]any{"resource_kind": "source", "resource": other, "timeout": "10s"})
	assert.True(t, isError)
	assert.Contains(t, foreign, "There is no such")
}

func TestMCPTools_AnAgentWithThePermissionChangesTheLimitsOfMCPItself(t *testing.T) {
	f := newMCPToolsFixture(t)
	ctx := context.Background()
	session := f.adminSession(t)
	initial, err := f.deps.Settings.Get(ctx, f.admin)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _, _ = f.deps.Guardrails.UpdateSystem(ctx, f.admin, guardrails.SystemLimits{}, guardrails.SystemFields)
		_ = f.deps.Guardrails.DeleteSystemOverride(ctx, f.admin, guardrails.Subject{Kind: store.UserKindUser, Name: f.admin.Username}, "")
		_ = f.deps.Guardrails.DeleteSystemOverride(ctx, f.admin, guardrails.Subject{Kind: store.UserKindUser, Name: f.user.Username}, "")
		_, _, _ = f.deps.Settings.Update(ctx, f.admin, initial, nil)
	})

	set := mcpJSON[map[string]any](t, session, "update_system_guardrails", map[string]any{
		"mcp_rate_per_user": map[string]any{"requests": 1000, "period": "1m"},
	})
	assert.Equal(t, map[string]any{"requests": float64(1000), "period": "1m0s"}, set["mcp_rate_per_user"])
	assert.Equal(t, set["mcp_rate_per_user"], mcpJSON[map[string]any](t, session, "get_system_guardrails", map[string]any{})["mcp_rate_per_user"])

	quota := mcpJSON[map[string][]map[string]any](t, session, "get_system_quota", map[string]any{})
	require.Len(t, quota["counters"], 1)
	assert.Equal(t, "mcp", quota["counters"][0]["calls"])
	assert.EqualValues(t, 1000, quota["counters"][0]["limit"])
	assert.NotContains(t, quota["counters"][0], "personal")

	own := mcpJSON[map[string]any](t, session, "create_system_guardrail_override", map[string]any{
		"subject_kind": "user", "subject": f.admin.Username, "mcp_rate_per_user": map[string]any{"requests": 5000, "period": "1m"},
	})
	assert.Equal(t, f.admin.Username, own["subject"], "the key holds the permission, so the agent raises its own limit")
	quota = mcpJSON[map[string][]map[string]any](t, session, "get_system_quota", map[string]any{})
	assert.EqualValues(t, 5000, quota["counters"][0]["limit"])
	assert.Equal(t, true, quota["counters"][0]["personal"])

	mcpJSON[map[string]any](t, session, "create_system_guardrail_override", map[string]any{
		"subject_kind": "user", "subject": f.user.Username, "api_rate_per_user": map[string]any{"requests": 7, "period": "1s"},
	})
	list := mcpJSON[mcpItems](t, session, "list_system_guardrail_overrides", map[string]any{"filter": "subject.name='" + f.user.Username + "'"})
	assert.Equal(t, []any{f.user.Username}, list.values("subject"))
	changed := mcpJSON[map[string]any](t, session, "update_system_guardrail_override", map[string]any{
		"subject_kind": "user", "subject": f.user.Username, "clear": []string{"api_rate_per_user"},
		"mcp_rate_per_user": map[string]any{"requests": 0},
	})
	assert.NotContains(t, changed, "api_rate_per_user")
	assert.Equal(t, map[string]any{"requests": float64(0)}, changed["mcp_rate_per_user"])
	mcpJSON[map[string]any](t, session, "delete_system_guardrail_override", map[string]any{"subject_kind": "user", "subject": f.user.Username})
	absent, isError := mcpCall(t, session, "get_system_guardrail_override", map[string]any{"subject_kind": "user", "subject": f.user.Username})
	assert.True(t, isError)
	assert.Contains(t, absent, "There is no such")

	assert.Equal(t, string(initial.MCPAccess), mcpJSON[map[string]any](t, session, "get_system_settings", map[string]any{})["mcp_access"])
	assert.Equal(t, "permission", mcpJSON[map[string]any](t, session, "update_system_settings", map[string]any{"mcp_access": "permission"})["mcp_access"])
	bad, isError := mcpCall(t, session, "update_system_settings", map[string]any{"mcp_access": "sometimes"})
	assert.True(t, isError)
	assert.Contains(t, bad, "mcp_access:")
	assert.Equal(t, "everyone", mcpJSON[map[string]any](t, session, "update_system_settings", map[string]any{"mcp_access": "everyone"})["mcp_access"])

	key := issueToken(t, f.s, f.admin.ID, store.APITokenModeFull, nil)
	assert.Equal(t, "off", mcpJSON[map[string]any](t, session, "update_system_settings", map[string]any{"mcp_access": "off"})["mcp_access"])
	assert.Eventually(t, func() bool {
		resp, _ := f.post(t, key, nil)
		return resp.StatusCode != 200
	}, 2*settingsdomain.CacheTTL, 200*time.Millisecond, "the agent turned MCP off, and its own key stops with it")
}

func TestMCPTools_TheAuditLogThroughMCP(t *testing.T) {
	f := newMCPToolsFixture(t)
	session := f.adminSession(t)
	group := testutil.UniqueSlug(t, "audited")
	t.Cleanup(func() { _ = f.deps.RBAC.DeleteGroup(context.Background(), f.admin, group, "") })
	mcpJSON[map[string]any](t, session, "create_group", map[string]any{"slug": group, "name": "Audited"})

	whole := mcpJSON[mcpItems](t, session, "list_audit_events", map[string]any{"filter": "target_slug='" + group + "'"})
	require.Len(t, whole.Items, 1)
	event := whole.Items[0]
	assert.Equal(t, f.admin.Username, event["actor"])
	assert.Equal(t, "mcp", event["via"])
	assert.Equal(t, "group", event["target_kind"])

	history := mcpJSON[mcpItems](t, session, "list_audit_events", map[string]any{"object_kind": "group", "object": group})
	assert.Len(t, history.Items, 1)

	first := mcpJSON[map[string]any](t, session, "list_audit_events", map[string]any{"limit": 1})
	require.NotEmpty(t, first["next_cursor"])
	second := mcpJSON[mcpItems](t, session, "list_audit_events", map[string]any{"limit": 1, "cursor": first["next_cursor"]})
	require.Len(t, second.Items, 1)
	assert.NotEqual(t, first["items"].([]any)[0].(map[string]any)["id"], second.Items[0]["id"])

	for name, args := range map[string]map[string]any{
		"a bad time":       {"start_time": "yesterday"},
		"half an object":   {"object_kind": "group"},
		"mine and object":  {"mine": true, "object_kind": "group", "object": group},
		"a reversed range": {"start_time": "2026-02-01T00:00:00Z", "end_time": "2026-01-01T00:00:00Z"},
		"a bad cursor":     {"cursor": "nonsense"},
		"an unknown kind":  {"object_kind": "planet", "object": "mars"},
	} {
		text, isError := mcpCall(t, session, "list_audit_events", args)
		assert.True(t, isError, name)
		assert.NotContains(t, text, "internal error", name)
	}

	plain := f.session(t, f.key(t))
	refused, isError := mcpCall(t, plain, "list_audit_events", map[string]any{})
	assert.True(t, isError, "a user with no role does not read the whole log")
	assert.Contains(t, refused, "Set mine to true")
	mine, isError := mcpCall(t, plain, "list_audit_events", map[string]any{"mine": true})
	assert.False(t, isError, mine)
	assert.NotContains(t, mine, group, "the own history holds nothing about what others did")
}
