package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func reasonOf(err error) string {
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason()
		}
	}
	return ""
}

func TestGRPCRoles_CreateChangeDelete(t *testing.T) {
	c := newCoverageE2E(t)
	rs := telescopev1.NewRoleServiceClient(c.conn)
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	_, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)
	srcKind := telescopev1.ResourceKind_RESOURCE_KIND_SOURCE

	created, err := rs.CreateRole(c.ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
		Kind: srcKind, Name: "Readers " + testutil.UniqueProviderID(t), Description: "see and query",
		Permissions: []string{rbac.PermSourceRead, rbac.PermSourceUse},
	}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = rs.DeleteRole(c.ctx, &telescopev1.DeleteRoleRequest{Kind: srcKind, Slug: created.GetSlug()})
	})
	assert.NotEmpty(t, created.GetSlug(), "the slug comes from the name")
	assert.False(t, created.GetBuiltin())
	assert.Zero(t, created.GetBindingCount())
	assert.NotNil(t, created.GetCreateTime())
	assert.Equal(t, "see and query", created.GetDescription())

	t.Run("invalid roles name the field", func(t *testing.T) {
		_, err := rs.CreateRole(c.ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{Kind: srcKind, Name: "x", Permissions: []string{rbac.PermSourceUse}}})
		assert.Contains(t, violations(t, err), "role.permissions")
		_, err = rs.CreateRole(c.ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{Kind: srcKind, Slug: "tlsc-mine", Name: "x", Permissions: []string{rbac.PermSourceRead}}})
		assert.Contains(t, violations(t, err), "role.slug")
		_, err = rs.CreateRole(c.ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{Kind: srcKind, Name: created.GetName(), Permissions: []string{rbac.PermSourceRead}}})
		assert.Contains(t, violations(t, err), "role.name", "names are unique within a kind")
	})

	t.Run("a caller without the operation's permission", func(t *testing.T) {
		_, err := rs.CreateRole(c.as(t, c.admin, globalScope(rbac.PermGlobalGrantSource)), &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
			Kind: srcKind, Name: "y", Permissions: []string{rbac.PermSourceRead}}})
		st := status.Convert(err)
		assert.Equal(t, codes.PermissionDenied, st.Code())
		assert.Equal(t, "permission denied: needs "+rbac.PermGlobalCreateRole, st.Message())
	})

	t.Run("a caller who does not hold the permissions", func(t *testing.T) {
		ctx := c.as(t, c.admin, globalScope(rbac.PermGlobalCreateRole, rbac.PermGlobalGrantSource, rbac.PermGlobalReadSource))
		_, err := rs.CreateRole(ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
			Kind: srcKind, Name: "z", Permissions: []string{rbac.PermSourceRead, rbac.PermSourceUse}}})
		assert.Equal(t, codes.PermissionDenied, status.Code(err))
		assert.Equal(t, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS.String(), reasonOf(err))
		assert.Contains(t, status.Convert(err).Message(), rbac.PermGlobalUseSource)
	})

	t.Run("an update replaces the permissions and counts the bindings", func(t *testing.T) {
		bob := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, c.grant(c.ctx, sourceResource(src), user(bob.Username), created.GetSlug()))
		updated, err := rs.UpdateRole(c.ctx, &telescopev1.UpdateRoleRequest{
			Role:       &telescopev1.Role{Kind: srcKind, Slug: created.GetSlug(), Permissions: []string{rbac.PermSourceRead}, Name: "ignored"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"permissions"}},
		})
		require.NoError(t, err)
		assert.Equal(t, []string{rbac.PermSourceRead}, updated.GetPermissions())
		assert.Equal(t, created.GetName(), updated.GetName(), "a field outside the mask stays")
		assert.Equal(t, int32(1), updated.GetBindingCount())

		perms, err := rbac.SourcePermissionsFor(context.Background(), c.s, principalOf(bob), mustSourceID(t, c, src))
		require.NoError(t, err)
		assert.Equal(t, []string{rbac.PermSourceRead}, perms, "every holder gets the change at once")

		got, err := rs.GetRole(c.ctx, &telescopev1.GetRoleRequest{Kind: srcKind, Slug: created.GetSlug()})
		require.NoError(t, err)
		assert.Equal(t, int32(1), got.GetBindingCount())
		assert.NotNil(t, got.GetUpdateTime())
	})

	t.Run("built-in roles", func(t *testing.T) {
		_, err := rs.UpdateRole(c.ctx, &telescopev1.UpdateRoleRequest{
			Role:       &telescopev1.Role{Kind: srcKind, Slug: rbac.RoleSourceOwner, Name: "Boss"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		assert.Equal(t, codes.FailedPrecondition, status.Code(err))
		assert.Equal(t, telescopev1.ErrorReason_BUILTIN_ROLE.String(), reasonOf(err))
		_, err = rs.DeleteRole(c.ctx, &telescopev1.DeleteRoleRequest{Kind: srcKind, Slug: rbac.RoleSourceOwner})
		assert.Equal(t, telescopev1.ErrorReason_BUILTIN_ROLE.String(), reasonOf(err))
	})

	t.Run("a role that does not exist", func(t *testing.T) {
		_, err := rs.UpdateRole(c.ctx, &telescopev1.UpdateRoleRequest{
			Role:       &telescopev1.Role{Kind: srcKind, Slug: "nobody-made-this", Name: "x"},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
		})
		assert.Equal(t, codes.NotFound, status.Code(err))
		_, err = rs.DeleteRole(c.ctx, &telescopev1.DeleteRoleRequest{Kind: srcKind, Slug: "nobody-made-this"})
		assert.Equal(t, codes.NotFound, status.Code(err))
	})

	t.Run("output-only fields cannot be updated", func(t *testing.T) {
		_, err := rs.UpdateRole(c.ctx, &telescopev1.UpdateRoleRequest{
			Role:       &telescopev1.Role{Kind: srcKind, Slug: created.GetSlug()},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"binding_count"}},
		})
		assert.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("the list filters on the new fields", func(t *testing.T) {
		res, err := rs.ListRoles(c.ctx, &telescopev1.ListRolesRequest{Filter: `builtin = false and kind = "RESOURCE_KIND_SOURCE"`, PageSize: 200})
		require.NoError(t, err)
		require.NotEmpty(t, res.GetRoles())
		for _, r := range res.GetRoles() {
			assert.False(t, r.GetBuiltin())
		}
		_, err = rs.ListRoles(c.ctx, &telescopev1.ListRolesRequest{OrderBy: "binding_count desc", PageSize: 200})
		require.NoError(t, err)
	})

	t.Run("delete", func(t *testing.T) {
		_, err := rs.DeleteRole(c.ctx, &telescopev1.DeleteRoleRequest{Kind: srcKind, Slug: created.GetSlug()})
		require.NoError(t, err)
		_, err = rs.GetRole(c.ctx, &telescopev1.GetRoleRequest{Kind: srcKind, Slug: created.GetSlug()})
		assert.Equal(t, codes.NotFound, status.Code(err))
	})
}

func mustSourceID(t *testing.T, c coverageE2E, slug string) int64 {
	t.Helper()
	row, err := c.s.GetSourceBySlug(context.Background(), slug)
	require.NoError(t, err)
	return row.ID
}

func TestGRPCRoles_ListPermissionsIsOpenToEveryone(t *testing.T) {
	c := newCoverageE2E(t)
	rs := telescopev1.NewRoleServiceClient(c.conn)
	nobody := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	res, err := rs.ListPermissions(c.as(t, nobody), &telescopev1.ListPermissionsRequest{PageSize: 200})
	require.NoError(t, err)
	want := 0
	for _, k := range rbac.RoleKinds() {
		want += len(rbac.Catalog[k])
	}
	assert.Equal(t, int32(want), res.GetTotalSize())
	for _, p := range res.GetPermissions() {
		assert.NotEqual(t, rbac.PermManageOwnTokens, p.GetName(), "personal permissions are not role permissions")
		assert.NotEmpty(t, p.GetDescription())
	}
	sources, err := rs.ListPermissions(c.as(t, nobody), &telescopev1.ListPermissionsRequest{Filter: `kind = "RESOURCE_KIND_SOURCE"`, PageSize: 200})
	require.NoError(t, err)
	assert.Len(t, sources.GetPermissions(), len(rbac.Catalog[rbac.RoleKindSource]))
}

func TestGRPCRoles_AKindFullOfRolesIsExhausted(t *testing.T) {
	c := newCoverageE2E(t)
	rs := telescopev1.NewRoleServiceClient(c.conn)
	have, err := c.s.ListRolesOfKind(context.Background(), rbac.RoleKindServiceAccount)
	require.NoError(t, err)
	for i := len(have); i < roles.MaxPerKind; i++ {
		customRole(t, c.s, rbac.RoleKindServiceAccount, rbac.PermServiceAccountRead)
	}
	_, err = rs.CreateRole(c.ctx, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
		Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Name: testutil.UniqueSlug(t, "more"), Permissions: []string{rbac.PermServiceAccountRead}}})
	assert.Equal(t, codes.ResourceExhausted, status.Code(err))
}

func TestUIRoles_TheFormAndTheChanges(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := sessionFor(t, srv, admin)

	_, env := uiCall(t, srv, client, http.MethodGet, "/ui/v1/rbac/role-permissions/source", nil)
	require.True(t, env.Result, "%v", env.Errors)
	var form struct {
		Grant struct {
			Name    string `json:"name"`
			Allowed bool   `json:"allowed"`
		} `json:"grant"`
		Permissions []struct {
			Name    string `json:"name"`
			Needs   string `json:"needs"`
			Allowed bool   `json:"allowed"`
		} `json:"permissions"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &form))
	assert.Equal(t, rbac.PermGlobalGrantSource, form.Grant.Name)
	assert.True(t, form.Grant.Allowed)
	require.Len(t, form.Permissions, len(rbac.Catalog[rbac.RoleKindSource]))
	for _, p := range form.Permissions {
		assert.True(t, p.Allowed, "the admin may include %s", p.Name)
		if p.Name == rbac.PermViewHistory {
			assert.Equal(t, rbac.PermViewAuditLog, p.Needs)
		}
	}

	name := testutil.UniqueSlug(t, "ui-role")
	_, env = uiCall(t, srv, client, http.MethodPost, "/ui/v1/rbac/roles",
		map[string]any{"kind": "source", "name": name, "permissions": []string{rbac.PermSourceRead}})
	require.True(t, env.Result, "%v", env.Errors)
	var created struct {
		Slug         string `json:"slug"`
		BindingCount int    `json:"binding_count"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &created))
	assert.Equal(t, name, created.Slug)

	_, env = uiCall(t, srv, client, http.MethodPost, "/ui/v1/rbac/roles",
		map[string]any{"kind": "source", "name": "no read", "permissions": []string{rbac.PermSourceUse}})
	assert.Contains(t, env.Validation.Fields, "permissions")

	_, env = uiCall(t, srv, client, http.MethodPatch, "/ui/v1/rbac/roles/source/"+created.Slug, map[string]any{"description": "changed"})
	require.True(t, env.Result, "%v", env.Errors)
	_, env = uiCall(t, srv, client, http.MethodPatch, "/ui/v1/rbac/roles/source/"+rbac.RoleSourceOwner, map[string]any{"name": "Boss"})
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "a built-in role cannot be changed or deleted")

	_, env = uiCall(t, srv, client, http.MethodDelete, "/ui/v1/rbac/roles/source/"+created.Slug, nil)
	require.True(t, env.Result, "%v", env.Errors)

	nobody := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	code, _ := uiCall(t, srv, sessionFor(t, srv, nobody), http.MethodPost, "/ui/v1/rbac/roles",
		map[string]any{"kind": "source", "name": "x", "permissions": []string{rbac.PermSourceRead}})
	assert.Equal(t, http.StatusForbidden, code)
}

func TestUIRoles_ThePagedListAndWhatCanBeGranted(t *testing.T) {
	c := newCoverageE2E(t)
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	_, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)
	odd := customRole(t, c.s, rbac.RoleKindSource, rbac.PermSourceRead, "teleport")

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, c.s))
	admin := sessionFor(t, srv, c.admin)

	type page struct {
		Items []struct {
			Slug string `json:"slug"`
			Type string `json:"type"`
		} `json:"items"`
		Total int `json:"total"`
	}
	list := func(query string) page {
		_, env := uiCall(t, srv, admin, http.MethodGet, "/ui/v1/rbac/roles?"+query, nil)
		require.True(t, env.Result, "%s: %v", query, env.Errors)
		var p page
		require.NoError(t, json.Unmarshal(env.Data, &p))
		return p
	}
	first := list("limit=5")
	assert.Len(t, first.Items, 5)
	assert.Greater(t, first.Total, 5, "a page, with the total of every role")
	assert.Equal(t, "global", first.Items[0].Type, "by kind, then slug, by default")
	sources := list("kind=source&limit=200")
	for _, r := range sources.Items {
		assert.Equal(t, "source", r.Type)
	}
	found := list("q=" + odd.Slug)
	require.Len(t, found.Items, 1)
	assert.Equal(t, odd.Slug, found.Items[0].Slug)
	_, env := uiCall(t, srv, admin, http.MethodGet, "/ui/v1/rbac/roles?sort=permissions", nil)
	assert.False(t, env.Result, "an unknown sort key is refused")

	type grantableRow struct {
		Slug    string   `json:"slug"`
		Allowed bool     `json:"allowed"`
		Missing []string `json:"missing"`
	}
	grantable := func(client *http.Client, path string) (bool, []grantableRow) {
		_, env := uiCall(t, srv, client, http.MethodGet, path, nil)
		var rows []grantableRow
		if env.Result {
			require.NoError(t, json.Unmarshal(env.Data, &rows))
		}
		return env.Result, rows
	}
	owner := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, c.grant(c.ctx, sourceResource(src), user(owner.Username), rbac.RoleSourceOwner))
	ok, rows := grantable(sessionFor(t, srv, owner), "/ui/v1/sources/"+src+"/grantable-roles")
	require.True(t, ok)
	byRole := map[string]grantableRow{}
	for _, r := range rows {
		byRole[r.Slug] = r
	}
	assert.True(t, byRole[rbac.RoleSourceRawQueryUser].Allowed, "an owner holds every built-in source role's permissions")
	assert.False(t, byRole[odd.Slug].Allowed)
	assert.Equal(t, []string{"teleport"}, byRole[odd.Slug].Missing, "an unknown permission can never be covered")

	nobody := sessionFor(t, srv, testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12"))
	ok, _ = grantable(nobody, "/ui/v1/sources/"+src+"/grantable-roles")
	assert.False(t, ok, "without grant on the source there is nothing to offer")
	ok, rows = grantable(admin, "/ui/v1/rbac/grantable-roles")
	require.True(t, ok)
	for _, r := range rows {
		assert.True(t, r.Allowed, "the admin may grant %s", r.Slug)
	}
	code, _ := uiCall(t, srv, nobody, http.MethodGet, "/ui/v1/rbac/grantable-roles", nil)
	assert.Equal(t, http.StatusForbidden, code)
}
