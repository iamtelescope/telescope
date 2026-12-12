package integration

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type permissionCase struct {
	name string
	kind string
	perm string
	call func(t *testing.T, ctx context.Context, caller model.Principal) error
}

func allBut(perms []rbac.Permission, but string) []string {
	out := []string{}
	for _, p := range perms {
		if p.Name != but {
			out = append(out, p.Name)
		}
	}
	return out
}

func TestPermissions_EachOperationOpensWithItsOwnPermissionOnly(t *testing.T) {
	a := newAuditE2E(t)
	bg := context.Background()
	users := telescopev1.NewUserServiceClient(a.conn)
	groups := telescopev1.NewGroupServiceClient(a.conn)
	roles := telescopev1.NewRoleServiceClient(a.conn)
	access := telescopev1.NewAccessServiceClient(a.conn)
	history := telescopev1.NewAuditServiceClient(a.conn)
	accounts := sadomain.NewService(a.s, tokensdomain.NewService(a.s, testutil.AuditRecorder()), testutil.AuditRecorder())

	bob := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
	grp := testutil.UniqueSlug(t, "grp")
	_, err := groups.CreateGroup(a.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: grp, Name: grp}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = groups.DeleteGroup(a.ctx, &telescopev1.DeleteGroupRequest{Slug: grp}) })
	freshGroup := func(t *testing.T) string {
		slug := testutil.UniqueSlug(t, "grp")
		_, err := groups.CreateGroup(a.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: slug}})
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = groups.DeleteGroup(a.ctx, &telescopev1.DeleteGroupRequest{Slug: slug}) })
		return slug
	}
	connID, conn := a.connection(t)
	t.Cleanup(func() { _, _ = a.conns.DeleteConnection(a.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	srcID, src := a.source(t, conn)
	dropSource(t, grpcClients{sources: a.sources}, a.ctx, src)
	window := func(req *telescopev1.ListAuditEventsRequest) *telescopev1.ListAuditEventsRequest {
		req.StartTime = timestamppb.New(a.from)
		req.EndTime = timestamppb.New(time.Now().Add(time.Minute))
		return req
	}
	guardrails := func(kind telescopev1.ResourceKind, name string) func(*testing.T, context.Context, model.Principal) error {
		return func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := a.guards.UpdateGuardrails(ctx, &telescopev1.UpdateGuardrailsRequest{
				Guardrails: &telescopev1.Guardrails{Resource: &telescopev1.Resource{Kind: kind, Name: name}, Timeout: durationpb.New(time.Minute)},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"timeout"}},
			})
			return err
		}
	}
	override := func(kind telescopev1.ResourceKind, name string) func(*testing.T, context.Context, model.Principal) error {
		return func(t *testing.T, ctx context.Context, _ model.Principal) error {
			subject := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
			_, err := a.guards.CreateGuardrailOverride(ctx, &telescopev1.CreateGuardrailOverrideRequest{
				GuardrailOverride: &telescopev1.GuardrailOverride{
					Resource: &telescopev1.Resource{Kind: kind, Name: name}, Subject: user(subject.Username), BypassShared: true,
				},
			})
			return err
		}
	}

	cases := []permissionCase{
		{"ListUsers", rbac.RoleKindGlobal, rbac.PermGlobalReadUser, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := users.ListUsers(ctx, &telescopev1.ListUsersRequest{})
			return err
		}},
		{"GetUser", rbac.RoleKindGlobal, rbac.PermGlobalReadUser, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := users.GetUser(ctx, &telescopev1.GetUserRequest{Username: bob.Username})
			return err
		}},
		{"CreateUser", rbac.RoleKindGlobal, rbac.PermGlobalCreateUser, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			name := testutil.UniqueUsername(t)
			_, err := users.CreateUser(ctx, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name}})
			if err == nil {
				u, _ := a.s.GetUserByUsername(bg, name)
				t.Cleanup(func() { _ = a.s.DeleteUser(bg, u.ID) })
			}
			return err
		}},
		{"SetUserActive", rbac.RoleKindGlobal, rbac.PermGlobalEditUser, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := users.SetUserActive(ctx, &telescopev1.SetUserActiveRequest{Username: bob.Username, Active: true})
			return err
		}},
		{"RegenerateInvite", rbac.RoleKindGlobal, rbac.PermGlobalResetUser, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := users.RegenerateInvite(ctx, &telescopev1.RegenerateInviteRequest{Username: bob.Username})
			return err
		}},
		{"ListGroups", rbac.RoleKindGlobal, rbac.PermGlobalReadGroup, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.ListGroups(ctx, &telescopev1.ListGroupsRequest{})
			return err
		}},
		{"GetGroup", rbac.RoleKindGlobal, rbac.PermGlobalReadGroup, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.GetGroup(ctx, &telescopev1.GetGroupRequest{Slug: grp})
			return err
		}},
		{"ListGroupMembers", rbac.RoleKindGlobal, rbac.PermGlobalReadGroup, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.ListGroupMembers(ctx, &telescopev1.ListGroupMembersRequest{Group: grp})
			return err
		}},
		{"CreateGroup", rbac.RoleKindGlobal, rbac.PermGlobalCreateGroup, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			slug := testutil.UniqueSlug(t, "grp")
			_, err := groups.CreateGroup(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: slug}})
			t.Cleanup(func() { _, _ = groups.DeleteGroup(a.ctx, &telescopev1.DeleteGroupRequest{Slug: slug}) })
			return err
		}},
		{"UpdateGroup", rbac.RoleKindGlobal, rbac.PermGlobalEditGroup, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.UpdateGroup(ctx, &telescopev1.UpdateGroupRequest{
				Group:      &telescopev1.Group{Slug: grp, Name: testutil.UniqueSlug(t, "name")},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
			})
			return err
		}},
		{"UpdateGroup with nothing to change", rbac.RoleKindGlobal, rbac.PermGlobalEditGroup, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.UpdateGroup(ctx, &telescopev1.UpdateGroupRequest{
				Group: &telescopev1.Group{Slug: grp}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{}},
			})
			return err
		}},
		{"DeleteGroup", rbac.RoleKindGlobal, rbac.PermGlobalDeleteGroup, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := groups.DeleteGroup(ctx, &telescopev1.DeleteGroupRequest{Slug: freshGroup(t)})
			return err
		}},
		{"AddGroupMembers", rbac.RoleKindGlobal, rbac.PermGlobalManageMembersGroup, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			member := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
			_, err := groups.AddGroupMembers(ctx, &telescopev1.AddGroupMembersRequest{Group: grp, Members: []*telescopev1.Subject{user(member.Username)}})
			return err
		}},
		{"RemoveGroupMembers", rbac.RoleKindGlobal, rbac.PermGlobalManageMembersGroup, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			member := testutil.CreateLocalUser(t, a.s, testutil.UniqueUsername(t), "p@ssword12")
			_, err := groups.AddGroupMembers(a.ctx, &telescopev1.AddGroupMembersRequest{Group: grp, Members: []*telescopev1.Subject{user(member.Username)}})
			require.NoError(t, err)
			_, err = groups.RemoveGroupMembers(ctx, &telescopev1.RemoveGroupMembersRequest{Group: grp, Members: []*telescopev1.Subject{user(member.Username)}})
			return err
		}},
		{"ListRoleBindings global", rbac.RoleKindGlobal, rbac.PermGrantGlobalRole, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := access.ListRoleBindings(ctx, &telescopev1.ListRoleBindingsRequest{Resource: globalResource()})
			return err
		}},
		{"GrantRole global", rbac.RoleKindGlobal, rbac.PermGrantGlobalRole, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := access.GrantRole(ctx, &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: user(bob.Username), Role: rbac.RoleGlobalAuditor})
			return err
		}},
		{"RevokeRole global", rbac.RoleKindGlobal, rbac.PermGrantGlobalRole, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := access.GrantRole(a.ctx, &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: user(bob.Username), Role: rbac.RoleGlobalAuditor})
			require.NoError(t, err)
			_, err = access.RevokeRole(ctx, &telescopev1.RevokeRoleRequest{Resource: globalResource(), Subject: user(bob.Username), Role: rbac.RoleGlobalAuditor})
			return err
		}},
		{"ListRoles", rbac.RoleKindGlobal, rbac.PermGlobalReadRole, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := roles.ListRoles(ctx, &telescopev1.ListRolesRequest{})
			return err
		}},
		{"GetRole", rbac.RoleKindGlobal, rbac.PermGlobalReadRole, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := roles.GetRole(ctx, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: rbac.RoleSourceOwner})
			return err
		}},
		{"history of a user", rbac.RoleKindGlobal, rbac.PermGlobalReadUser, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := history.ListAuditEvents(ctx, window(&telescopev1.ListAuditEventsRequest{History: &telescopev1.ListAuditEventsRequest_Subject{
				Subject: user(bob.Username),
			}}))
			return err
		}},
		{"history of a group", rbac.RoleKindGlobal, rbac.PermGlobalReadGroup, func(_ *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := history.ListAuditEvents(ctx, window(&telescopev1.ListAuditEventsRequest{History: &telescopev1.ListAuditEventsRequest_Subject{
				Subject: group(grp),
			}}))
			return err
		}},
		{"accounts orphaned by a user", rbac.RoleKindGlobal, rbac.PermGlobalEditUser, func(_ *testing.T, _ context.Context, caller model.Principal) error {
			_, err := accounts.OrphanedBy(bg, caller, sadomain.OrphanQuery{Username: bob.Username})
			return err
		}},
		{"accounts orphaned by a group", rbac.RoleKindGlobal, rbac.PermGlobalDeleteGroup, func(_ *testing.T, _ context.Context, caller model.Principal) error {
			_, err := accounts.OrphanedBy(bg, caller, sadomain.OrphanQuery{GroupSlug: grp})
			return err
		}},
		{"UpdateGuardrails on a source", rbac.RoleKindSource, rbac.PermSourceManageGuardrails, guardrails(telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, src)},
		{"CreateGuardrailOverride on a source", rbac.RoleKindSource, rbac.PermSourceManageGuardrails, override(telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, src)},
		{"UpdateGuardrails on a connection", rbac.RoleKindConnection, rbac.PermConnectionManageGuardrails, guardrails(telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, conn)},
		{"CreateGuardrailOverride on a connection", rbac.RoleKindConnection, rbac.PermConnectionManageGuardrails, override(telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, conn)},
		{"CreateSavedView of the source", rbac.RoleKindSource, rbac.PermSourceManageSavedViews, func(t *testing.T, ctx context.Context, _ model.Principal) error {
			_, err := a.views.CreateSavedView(ctx, &telescopev1.CreateSavedViewRequest{Source: src, SavedView: &telescopev1.SavedView{
				Name: testutil.UniqueSlug(t, "view"), Scope: telescopev1.SavedViewScope_SAVED_VIEW_SCOPE_SOURCE,
			}})
			return err
		}},
	}

	roleItGives := map[string][]string{
		"GrantRole global":  rbac.Roles[rbac.RoleKindGlobal][rbac.RoleGlobalAuditor].Permissions,
		"RevokeRole global": rbac.Roles[rbac.RoleKindGlobal][rbac.RoleGlobalAuditor].Permissions,
	}
	alsoOpens := map[string][]string{
		"history of a user":  {rbac.PermViewAuditLog},
		"history of a group": {rbac.PermViewAuditLog},
		"ListRoles":          {rbac.PermGrantGlobalRole, rbac.PermGlobalGrantSource, rbac.PermGlobalGrantConnection, rbac.PermGlobalGrantServiceAccount},
		"GetRole":            {rbac.PermGlobalGrantSource},
	}

	as := func(t *testing.T, kind string, perms []string) (context.Context, model.Principal) {
		t.Helper()
		var scopes []store.APITokenScope
		tokenScope := &common.TokenScope{}
		switch kind {
		case rbac.RoleKindGlobal:
			scopes = append(scopes, store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: perms})
			tokenScope.Global = perms
		case rbac.RoleKindSource:
			scopes = append(scopes, store.APITokenScope{Kind: store.ScopeKindSource, SourceID: &srcID, Permissions: perms})
		case rbac.RoleKindConnection:
			scopes = append(scopes, store.APITokenScope{Kind: store.ScopeKindConnection, ConnectionID: &connID, Permissions: perms})
		}
		ctx := testutil.WithBearer(bg, issueToken(t, a.s, a.admin.ID, store.APITokenModeScoped, nil, scopes...))
		return ctx, model.Principal{ID: a.admin.ID, Username: a.admin.Username, Kind: store.UserKindUser, TokenScope: tokenScope}
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			catalog := rbac.TokenScopeCatalog()[c.kind]
			require.True(t, slices.ContainsFunc(catalog, func(p rbac.Permission) bool { return p.Name == c.perm }), "%s is in the %s catalogue", c.perm, c.kind)
			base := []string{}
			if c.kind != rbac.RoleKindGlobal {
				base = append(base, rbac.PermSourceRead)
			}

			others := slices.DeleteFunc(allBut(catalog, c.perm), func(p string) bool { return slices.Contains(alsoOpens[c.name], p) })
			ctx, caller := as(t, c.kind, others)
			err := c.call(t, ctx, caller)
			require.Error(t, err, "every other permission together does not open %s", c.name)
			if st, ok := status.FromError(err); ok && st.Code() != codes.Unknown {
				assert.Equal(t, codes.PermissionDenied, st.Code(), st.Message())
				if strings.HasPrefix(st.Message(), "permission denied: needs ") {
					assert.Equal(t, "permission denied: needs "+c.perm, st.Message())
				}
			} else {
				assert.ErrorIs(t, err, sadomain.ErrForbidden)
			}

			ctx, caller = as(t, c.kind, append(append(base, c.perm), roleItGives[c.name]...))
			assert.NoError(t, c.call(t, ctx, caller), "%s alone opens %s", c.perm, c.name)
		})
	}
}

func TestPermissions_GlobalRolesOfAUserOrGroupNeedGrantGlobalRole(t *testing.T) {
	s := requireStore(t)
	bg := context.Background()
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	svc := rbacdomain.NewService(s, testutil.AuditRecorder())
	caller := func(perms ...string) model.Principal {
		return model.Principal{ID: admin.ID, Username: admin.Username, Kind: store.UserKindUser, TokenScope: &common.TokenScope{Global: perms}}
	}

	reader := caller(rbac.PermGlobalReadUser, rbac.PermGlobalReadGroup)
	u, err := svc.GetUser(bg, reader, admin.Username)
	require.NoError(t, err)
	require.NotEmpty(t, u.Groups)
	for _, g := range u.Groups {
		assert.Empty(t, g.Roles, "global_read_user does not show the global roles of %s", g.Slug)
	}
	g, err := svc.GetGroup(bg, reader, u.Groups[0].Slug)
	require.NoError(t, err)
	assert.Empty(t, g.Roles, "global_read_group does not show the global roles of a group")

	granter := caller(rbac.PermGlobalReadUser, rbac.PermGlobalReadGroup, rbac.PermGrantGlobalRole)
	u, err = svc.GetUser(bg, granter, admin.Username)
	require.NoError(t, err)
	assert.True(t, slices.ContainsFunc(u.Groups, func(g rbacdomain.GroupRef) bool { return slices.Contains(g.Roles, rbac.RoleGlobalAdmin) }))
	g, err = svc.GetGroup(bg, granter, u.Groups[0].Slug)
	require.NoError(t, err)
	assert.Contains(t, g.Roles, rbac.RoleGlobalAdmin)
}
