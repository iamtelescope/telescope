package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/durationpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIv1Unmanage_EveryKindOfObject(t *testing.T) {
	s := requireStore(t)
	g := testutil.NewGRPC(t, s)
	c := newRBACClients(t, s)
	guards := telescopev1.NewGuardrailServiceClient(g.Conn)
	views := telescopev1.NewSavedViewServiceClient(g.Conn)
	accounts := telescopev1.NewServiceAccountServiceClient(g.Conn)
	settings := telescopev1.NewSystemSettingsServiceClient(g.Conn)
	admin, ctx := grpcAdmin(t, s)
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, admin.Username, "p@ssword12")
	viewer := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	outsider := newCookieClient(t)
	loginAsUser(t, srv, outsider, viewer.Username, "p@ssword12")
	readerUser := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	readRole := customRole(t, s, rbac.RoleKindGlobal, rbac.PermGlobalReadUser, rbac.PermGlobalReadGroup, rbac.PermGlobalReadRole,
		rbac.PermGlobalReadConnection, rbac.PermGlobalReadSource, rbac.PermGlobalUseSource, rbac.PermGlobalReadServiceAccount, rbac.PermViewGuardrailUsage)
	require.NoError(t, s.GrantGlobalRoleToUser(context.Background(), readerUser.ID, readRole.Slug))
	reader := newCookieClient(t)
	loginAsUser(t, srv, reader, readerUser.Username, "p@ssword12")

	tf := strp("terraform")
	connSlug, srcSlug := testutil.UniqueSlug(t, "conn"), testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, ctx, connSlug)
	dropSource(t, c.grpcClients, ctx, srcSlug)
	conn := clickhouseConnection(connSlug, "Prod")
	conn.Manager = tf
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: conn})
	require.NoError(t, err)
	src := clickhouseSource(srcSlug, "Events", connSlug)
	src.Manager = tf
	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: src})
	require.NoError(t, err)
	source := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: srcSlug}
	connection := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: connSlug}
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	subject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: person.Username}

	view, err := views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: srcSlug, SavedView: &telescopev1.SavedView{
		Name: "Mine", Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_PERSONAL, Manager: tf,
	}})
	require.NoError(t, err)
	role := &telescopev1.Role{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: testutil.UniqueSlug(t, "role"), Name: "Reader", Permissions: []string{rbac.PermSourceRead}, Manager: tf}
	_, err = c.roles.CreateRole(ctx, &telescopev1.CreateRoleRequest{Role: role})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.roles.DeleteRole(ctx, &telescopev1.DeleteRoleRequest{Kind: role.GetKind(), Slug: role.GetSlug(), IgnoreManager: true})
	})
	groupSlug := testutil.UniqueSlug(t, "grp")
	_, err = c.groups.CreateGroup(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: groupSlug, Name: "Team", Manager: tf}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.groups.DeleteGroup(ctx, &telescopev1.DeleteGroupRequest{Slug: groupSlug, IgnoreManager: true})
	})
	saSlug := testutil.UniqueSlug(t, "sa")
	_, err = accounts.CreateServiceAccount(ctx, &telescopev1.CreateServiceAccountRequest{ServiceAccount: &telescopev1.ServiceAccount{Slug: saSlug, Manager: tf}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = accounts.DeleteServiceAccount(ctx, &telescopev1.DeleteServiceAccountRequest{Slug: saSlug, IgnoreManager: true})
	})
	account := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Name: saSlug}
	_, err = c.users.SetUserManager(ctx, &telescopev1.SetUserManagerRequest{Username: person.Username, Manager: "terraform"})
	require.NoError(t, err)

	guardrails := func(r *telescopev1.Resource) func() string {
		_, err := guards.UpdateGuardrails(ctx, &telescopev1.UpdateGuardrailsRequest{Guardrails: &telescopev1.Guardrails{Resource: r, Manager: tf}, UpdateMask: mask([]string{"manager"})})
		require.NoError(t, err)
		return func() string {
			got, err := guards.GetGuardrails(ctx, &telescopev1.GetGuardrailsRequest{Resource: r})
			require.NoError(t, err)
			return got.GetManager()
		}
	}
	override := func(r *telescopev1.Resource) func() string {
		_, err := guards.CreateGuardrailOverride(ctx, &telescopev1.CreateGuardrailOverrideRequest{GuardrailOverride: &telescopev1.GuardrailOverride{Resource: r, Subject: subject, BypassShared: true, Manager: tf}})
		require.NoError(t, err)
		return func() string {
			got, err := guards.GetGuardrailOverride(ctx, &telescopev1.GetGuardrailOverrideRequest{Resource: r, Subject: subject})
			require.NoError(t, err)
			return got.GetManager()
		}
	}
	binding := func(r *telescopev1.Resource, sub *telescopev1.Subject, slug string) func() string {
		_, err := c.access.GrantRole(ctx, &telescopev1.GrantRoleRequest{Resource: r, Subject: sub, Role: slug, Manager: "terraform"})
		require.NoError(t, err)
		return func() string {
			got, err := c.access.ListRoleBindings(ctx, &telescopev1.ListRoleBindingsRequest{Resource: r, Subject: sub, Filter: `role = "` + slug + `"`})
			require.NoError(t, err)
			require.Len(t, got.GetRoleBindings(), 1)
			return got.GetRoleBindings()[0].GetManager()
		}
	}
	global := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL}
	groupSubject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: groupSlug}
	accountSubject := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: saSlug}
	who := map[string]any{"kind": "user", "name": person.Username}

	_, err = guards.UpdateSystemGuardrails(ctx, &telescopev1.UpdateSystemGuardrailsRequest{SystemGuardrails: &telescopev1.SystemGuardrails{Manager: tf}, UpdateMask: mask([]string{"manager"})})
	require.NoError(t, err)
	_, err = settings.UpdateSystemSettings(ctx, &telescopev1.UpdateSystemSettingsRequest{SystemSettings: &telescopev1.SystemSettings{Manager: tf}, UpdateMask: mask([]string{"manager"})})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = guards.UpdateSystemGuardrails(ctx, &telescopev1.UpdateSystemGuardrailsRequest{SystemGuardrails: &telescopev1.SystemGuardrails{Manager: strp("")}, UpdateMask: mask([]string{"manager"}), IgnoreManager: true})
		_, _ = settings.UpdateSystemSettings(ctx, &telescopev1.UpdateSystemSettingsRequest{SystemSettings: &telescopev1.SystemSettings{Manager: strp("")}, UpdateMask: mask([]string{"manager"}), IgnoreManager: true})
	})
	currentRate, err := guards.GetSystemGuardrails(ctx, &telescopev1.GetSystemGuardrailsRequest{})
	require.NoError(t, err)
	_, err = guards.CreateSystemGuardrailOverride(ctx, &telescopev1.CreateSystemGuardrailOverrideRequest{SystemGuardrailOverride: &telescopev1.SystemGuardrailOverride{
		Subject: subject, ApiRatePerUser: currentRate.GetApiRatePerUser(), McpRatePerUser: &telescopev1.RateLimit{Requests: 50, Period: durationpb.New(time.Minute)}, Manager: tf,
	}})
	require.NoError(t, err)

	for _, tc := range []struct {
		name, path string
		body       any
		label      func() string
	}{
		{"source guardrails", "/ui/v1/sources/" + srcSlug + "/guardrails/unmanage", nil, guardrails(source)},
		{"connection guardrails", "/ui/v1/connections/" + connSlug + "/guardrails/unmanage", nil, guardrails(connection)},
		{"source override", "/ui/v1/sources/" + srcSlug + "/guardrails/overrides/" + person.Username + "/unmanage?subject_kind=user", nil, override(source)},
		{"connection override", "/ui/v1/connections/" + connSlug + "/guardrails/overrides/" + person.Username + "/unmanage?subject_kind=user", nil, override(connection)},
		{"source role", "/ui/v1/sources/" + srcSlug + "/unmanage-role", map[string]any{"subject": who, "role": rbac.RoleSourceViewer}, binding(source, subject, rbac.RoleSourceViewer)},
		{"connection role", "/ui/v1/connections/" + connSlug + "/unmanage-role", map[string]any{"subject": who, "role": rbac.RoleConnectionViewer}, binding(connection, subject, rbac.RoleConnectionViewer)},
		{"service account role", "/ui/v1/service-accounts/" + saSlug + "/unmanage-role", map[string]any{"subject": who, "role": rbac.RoleServiceAccountOwner}, binding(account, subject, rbac.RoleServiceAccountOwner)},
		{"global role of a user", "/ui/v1/rbac/users/" + person.Username + "/unmanage-role", map[string]any{"role": rbac.RoleGlobalSourceManager}, binding(global, subject, rbac.RoleGlobalSourceManager)},
		{"global role of a group", "/ui/v1/rbac/groups/" + groupSlug + "/unmanage-role", map[string]any{"role": rbac.RoleGlobalSourceManager}, binding(global, groupSubject, rbac.RoleGlobalSourceManager)},
		{"global role of a service account", "/ui/v1/rbac/service-accounts/" + saSlug + "/unmanage-role", map[string]any{"role": rbac.RoleGlobalSourceManager}, binding(global, accountSubject, rbac.RoleGlobalSourceManager)},
		{"saved view", "/ui/v1/sources/" + srcSlug + "/saved-views/" + view.GetSlug() + "/unmanage", nil, func() string {
			got, err := views.GetSavedView(ctx, &telescopev1.GetSavedViewRequest{Source: srcSlug, Slug: view.GetSlug()})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"role", "/ui/v1/rbac/roles/source/" + role.GetSlug() + "/unmanage", nil, func() string {
			got, err := c.roles.GetRole(ctx, &telescopev1.GetRoleRequest{Kind: role.GetKind(), Slug: role.GetSlug()})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"group", "/ui/v1/rbac/groups/" + groupSlug + "/unmanage", nil, func() string {
			got, err := c.groups.GetGroup(ctx, &telescopev1.GetGroupRequest{Slug: groupSlug})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"user", "/ui/v1/rbac/users/" + person.Username + "/unmanage", nil, func() string {
			got, err := c.users.GetUser(ctx, &telescopev1.GetUserRequest{Username: person.Username})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"service account", "/ui/v1/service-accounts/" + saSlug + "/unmanage", nil, func() string {
			got, err := accounts.GetServiceAccount(ctx, &telescopev1.GetServiceAccountRequest{Slug: saSlug})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"system guardrails", "/ui/v1/guardrails/system/unmanage", nil, func() string {
			got, err := guards.GetSystemGuardrails(ctx, &telescopev1.GetSystemGuardrailsRequest{})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"system override", "/ui/v1/guardrails/system/overrides/user/" + person.Username + "/unmanage", nil, func() string {
			got, err := guards.GetSystemGuardrailOverride(ctx, &telescopev1.GetSystemGuardrailOverrideRequest{Subject: subject})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"system settings", "/ui/v1/system-settings/unmanage", nil, func() string {
			got, err := settings.GetSystemSettings(ctx, &telescopev1.GetSystemSettingsRequest{})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"source", "/ui/v1/sources/" + srcSlug + "/unmanage", nil, func() string {
			got, err := c.sources.GetSource(ctx, &telescopev1.GetSourceRequest{Slug: srcSlug})
			require.NoError(t, err)
			return got.GetManager()
		}},
		{"connection", "/ui/v1/connections/" + connSlug + "/unmanage", nil, func() string {
			got, err := c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: connSlug})
			require.NoError(t, err)
			return got.GetManager()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Equal(t, "terraform", tc.label())
			for who, refused := range map[string]*http.Client{"someone without a role": outsider, "someone who can read but not edit": reader} {
				resp, err := postJSON(t, srv, refused, tc.path, tc.body)
				require.NoError(t, err)
				raw := readAndClose(t, resp)
				if resp.StatusCode == http.StatusOK {
					var env rbacResponseEnvelope
					require.NoError(t, json.Unmarshal(raw, &env))
					assert.False(t, env.Result, "%s: %s", who, raw)
				} else {
					assert.Equal(t, http.StatusForbidden, resp.StatusCode, "%s: %s", who, raw)
				}
				assert.Equal(t, "terraform", tc.label(), "%s: a refused request keeps the label", who)
			}

			resp, err := postJSON(t, srv, client, tc.path, tc.body)
			require.NoError(t, err)
			raw := readAndClose(t, resp)
			assert.True(t, decodeEnvelope(t, raw).Result, "%s", raw)
			assert.Empty(t, tc.label())

			resp, err = postJSON(t, srv, client, tc.path, tc.body)
			require.NoError(t, err)
			raw = readAndClose(t, resp)
			assert.True(t, decodeEnvelope(t, raw).Result, "a second time changes nothing: %s", raw)
		})
	}

	t.Run("the reader does see the objects", func(t *testing.T) {
		for _, path := range []string{"/ui/v1/sources/" + srcSlug, "/ui/v1/connections/" + connSlug, "/ui/v1/rbac/groups/" + groupSlug,
			"/ui/v1/rbac/users/" + person.Username, "/ui/v1/service-accounts/" + saSlug} {
			resp, err := reader.Get(srv.URL + path)
			require.NoError(t, err)
			raw := readAndClose(t, resp)
			assert.True(t, decodeEnvelope(t, raw).Result, "%s: %s", path, raw)
		}
	})

	t.Run("a binding that is not there", func(t *testing.T) {
		resp, err := postJSON(t, srv, client, "/ui/v1/sources/"+srcSlug+"/unmanage-role", map[string]any{"subject": who, "role": rbac.RoleSourceOwner})
		require.NoError(t, err)
		env := decodeEnvelope(t, readAndClose(t, resp))
		assert.False(t, env.Result)
		assert.Equal(t, []string{"Grant does not exist"}, env.Errors)
	})

	t.Run("only the owner unmanages a personal view", func(t *testing.T) {
		require.NoError(t, s.GrantGlobalRoleToUser(context.Background(), viewer.ID, rbac.RoleGlobalAdmin))
		_, err := views.UpdateSavedView(ctx, &telescopev1.UpdateSavedViewRequest{Source: srcSlug, SavedView: &telescopev1.SavedView{Slug: view.GetSlug(), Manager: tf}, UpdateMask: mask([]string{"manager"})})
		require.NoError(t, err)
		resp, err := postJSON(t, srv, outsider, "/ui/v1/sources/"+srcSlug+"/saved-views/"+view.GetSlug()+"/unmanage", nil)
		require.NoError(t, err)
		assert.False(t, decodeEnvelope(t, readAndClose(t, resp)).Result)
	})
}
