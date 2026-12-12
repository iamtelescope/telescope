package integration

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func customRole(t *testing.T, s store.Store, kind string, perms ...string) store.Role {
	t.Helper()
	slug := testutil.UniqueSlug(t, "role")
	r, err := s.CreateRole(context.Background(), store.CreateRoleParams{Kind: kind, Slug: slug, Name: slug, Permissions: perms})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteRole(context.Background(), r.ID) })
	return r
}

func TestCustomRoles_GivePermissionsLikeBuiltIns(t *testing.T) {
	c := newCoverageE2E(t)
	ctx := context.Background()
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	srcID, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)

	carol := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	reader := customRole(t, c.s, rbac.RoleKindSource, rbac.PermSourceRead, rbac.PermSourceUse, rbac.PermSourceManageSavedViews)
	require.NoError(t, c.s.GrantSourceRoleToUser(ctx, srcID, carol.ID, reader.Slug))

	t.Run("on the object", func(t *testing.T) {
		perms, err := rbac.SourcePermissionsFor(ctx, c.s, principalOf(carol), srcID)
		require.NoError(t, err)
		assert.Equal(t, []string{rbac.PermSourceManageSavedViews, rbac.PermSourceRead, rbac.PermSourceUse}, perms)
	})

	t.Run("in the lists", func(t *testing.T) {
		list, err := c.sources.ListSources(c.as(t, carol), &telescopev1.ListSourcesRequest{PageSize: 200})
		require.NoError(t, err)
		assert.True(t, slices.ContainsFunc(list.GetSources(), func(s *telescopev1.Source) bool { return s.GetSlug() == src }),
			"a custom role that gives read lists the source")
	})

	t.Run("globally", func(t *testing.T) {
		auditor := customRole(t, c.s, rbac.RoleKindGlobal, rbac.PermViewAuditLog)
		require.NoError(t, c.s.GrantGlobalRoleToUser(ctx, carol.ID, auditor.Slug))
		perms, err := rbac.GlobalPermissionsFor(ctx, c.s, principalOf(carol))
		require.NoError(t, err)
		assert.Contains(t, perms, rbac.PermViewAuditLog)
	})

	t.Run("granted through the API like a built-in role", func(t *testing.T) {
		dave := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, c.grant(c.ctx, sourceResource(src), user(dave.Username), reader.Slug))
		assert.True(t, hasSourceRoleBinding(t, c.s, src, dave.ID, reader.Slug))
		require.NoError(t, c.revoke(c.ctx, sourceResource(src), user(dave.Username), reader.Slug))
	})

	t.Run("a binding to a role that does not exist gives nothing", func(t *testing.T) {
		erin := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, c.s.GrantSourceRoleToUser(ctx, srcID, erin.ID, "no-such-role"))
		perms, err := rbac.SourcePermissionsFor(ctx, c.s, principalOf(erin), srcID)
		require.NoError(t, err)
		assert.Empty(t, perms)
		err = c.grant(c.ctx, sourceResource(src), user(erin.Username), "no-such-role")
		assert.Equal(t, codes.InvalidArgument, status.Code(err), "an unknown role cannot be granted")
	})

	t.Run("an unknown permission in a role gives nothing and blocks its coverage", func(t *testing.T) {
		odd := customRole(t, c.s, rbac.RoleKindSource, rbac.PermSourceRead, "teleport")
		frank := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, c.s.GrantSourceRoleToUser(ctx, srcID, frank.ID, odd.Slug))
		perms, err := rbac.SourcePermissionsFor(ctx, c.s, principalOf(frank), srcID)
		require.NoError(t, err)
		assert.Equal(t, []string{rbac.PermSourceRead}, perms)
		requireNotCovered(t, c.revoke(c.ctx, sourceResource(src), user(frank.Username), odd.Slug), odd.Slug, "teleport")
		_, err = telescopev1.NewUserServiceClient(c.conn).SetUserActive(c.ctx, &telescopev1.SetUserActiveRequest{Username: frank.Username, Active: false})
		msg := requireExceeds(t, err)
		assert.Contains(t, msg, "teleport", "even the admin cannot act on a holder of an unknown permission")
	})
}

func TestCustomRoles_TheCatalogShowsWhatTheCallerMayGrant(t *testing.T) {
	c := newCoverageE2E(t)
	roles := telescopev1.NewRoleServiceClient(c.conn)
	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	_, src := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, src)
	sourceRole := customRole(t, c.s, rbac.RoleKindSource, rbac.PermSourceRead)
	globalRole := customRole(t, c.s, rbac.RoleKindGlobal, rbac.PermViewAuditLog)

	kinds := func(ctx context.Context) ([]telescopev1.ResourceKind, []string, error) {
		res, err := roles.ListRoles(ctx, &telescopev1.ListRolesRequest{PageSize: 200})
		if err != nil {
			return nil, nil, err
		}
		var ks []telescopev1.ResourceKind
		var slugs []string
		for _, r := range res.GetRoles() {
			if !slices.Contains(ks, r.GetKind()) {
				ks = append(ks, r.GetKind())
			}
			slugs = append(slugs, r.GetSlug())
		}
		return ks, slugs, nil
	}

	nobody := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	_, _, err := kinds(c.as(t, nobody))
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "no grant anywhere shows no roles")

	owner := testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, c.grant(c.ctx, sourceResource(src), user(owner.Username), rbac.RoleSourceOwner))
	ks, slugs, err := kinds(c.as(t, owner))
	require.NoError(t, err)
	assert.Equal(t, []telescopev1.ResourceKind{telescopev1.ResourceKind_RESOURCE_KIND_SOURCE}, ks, "grant on a source shows source roles")
	assert.Contains(t, slugs, sourceRole.Slug)
	assert.Contains(t, slugs, rbac.RoleSourceOwner)
	_, err = roles.GetRole(c.as(t, owner), &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Slug: globalRole.Slug})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	ks, slugs, err = kinds(c.as(t, c.admin, globalScope(rbac.PermGrantGlobalRole)))
	require.NoError(t, err)
	assert.Equal(t, []telescopev1.ResourceKind{telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL}, ks, "grant_global_role shows global roles")
	assert.Contains(t, slugs, globalRole.Slug)

	ks, _, err = kinds(c.as(t, c.admin, globalScope(rbac.PermGlobalReadRole)))
	require.NoError(t, err)
	assert.Len(t, ks, 4, "global_read_role shows every kind")

	got, err := roles.GetRole(c.ctx, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: sourceRole.Slug})
	require.NoError(t, err)
	assert.False(t, got.GetBuiltin())
	assert.Equal(t, sourceRole.Name, got.GetName())
	assert.Equal(t, []string{rbac.PermSourceRead}, got.GetPermissions())
}
