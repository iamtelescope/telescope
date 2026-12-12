package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type rbacClients struct {
	grpcClients
	access telescopev1.AccessServiceClient
	roles  telescopev1.RoleServiceClient
	users  telescopev1.UserServiceClient
	groups telescopev1.GroupServiceClient
	ident  telescopev1.IdentityServiceClient
}

func newRBACClients(t *testing.T, s store.Store) rbacClients {
	g := testutil.NewGRPC(t, s)
	return rbacClients{
		grpcClients: grpcClients{
			conns:   telescopev1.NewConnectionServiceClient(g.Conn),
			sources: telescopev1.NewSourceServiceClient(g.Conn),
		},
		access: telescopev1.NewAccessServiceClient(g.Conn),
		roles:  telescopev1.NewRoleServiceClient(g.Conn),
		users:  telescopev1.NewUserServiceClient(g.Conn),
		groups: telescopev1.NewGroupServiceClient(g.Conn),
		ident:  telescopev1.NewIdentityServiceClient(g.Conn),
	}
}

func grpcAdmin(t *testing.T, s store.Store) (store.User, context.Context) {
	t.Helper()
	u := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	return u, testutil.WithBearer(context.Background(), issueToken(t, s, u.ID, store.APITokenModeFull, nil))
}

func grpcServiceAccount(t *testing.T, s store.Store, createdBy int64) store.ServiceAccount {
	t.Helper()
	sa, err := s.CreateServiceAccount(context.Background(), store.CreateServiceAccountParams{
		Username: "grpc-" + testutil.UniqueProviderID(t), CreatedBy: createdBy, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), sa.ID) })
	return sa
}

func grpcGroup(t *testing.T, c rbacClients, ctx context.Context, name string) *telescopev1.Group {
	t.Helper()
	g, err := c.groups.CreateGroup(ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: testutil.UniqueSlug(t, "grp"), Name: name}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = c.groups.DeleteGroup(ctx, &telescopev1.DeleteGroupRequest{Slug: g.GetSlug()}) })
	return g
}

func user(name string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_USER, Name: name}
}

func group(slug string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_GROUP, Name: slug}
}

func account(slug string) *telescopev1.Subject {
	return &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: slug}
}

func globalResource() *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL}
}

func sourceResource(slug string) *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Name: slug}
}

func connectionResource(slug string) *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Name: slug}
}

func serviceAccountResource(slug string) *telescopev1.Resource {
	return &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Name: slug}
}

func bindingKeys(bs []*telescopev1.RoleBinding) []string {
	out := make([]string, 0, len(bs))
	for _, b := range bs {
		out = append(out, b.GetSubject().GetKind().String()+"/"+b.GetSubject().GetName()+":"+b.GetRole())
	}
	return out
}

func TestGRPCRoles_Catalog(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)

	want := 0
	for _, kind := range rbac.RoleKinds() {
		want += len(rbac.RolesForKind(kind))
	}
	var all []*telescopev1.Role
	token := ""
	for {
		res, err := c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{PageSize: 5, PageToken: token})
		require.NoError(t, err)
		assert.Equal(t, int32(want), res.GetTotalSize())
		all = append(all, res.GetRoles()...)
		if token = res.GetNextPageToken(); token == "" {
			break
		}
	}
	assert.Len(t, all, want)

	conn, err := c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{Filter: `kind = "RESOURCE_KIND_CONNECTION"`})
	require.NoError(t, err)
	assert.Len(t, conn.GetRoles(), len(rbac.RolesForKind(rbac.RoleKindConnection)))
	for _, r := range conn.GetRoles() {
		assert.Equal(t, telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, r.GetKind())
	}

	listRoles := func(filter string) ([]*telescopev1.Role, error) {
		res, err := c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{Filter: filter, PageSize: 200})
		return res.GetRoles(), err
	}
	sameRole := func(a, b *telescopev1.Role) bool { return a.GetKind() == b.GetKind() && a.GetSlug() == b.GetSlug() }
	filteringtest.FindsByEveryField(t, rbacdomain.RoleFilter, owner(t, c, admin), listRoles, sameRole)
	editors, err := listRoles(`kind = "RESOURCE_KIND_SOURCE" and permissions has "` + rbac.PermSourceEdit + `"`)
	require.NoError(t, err)
	require.NotEmpty(t, editors)
	for _, r := range editors {
		assert.Contains(t, r.GetPermissions(), rbac.PermSourceEdit)
	}
	byName, err := c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{Filter: `kind = "RESOURCE_KIND_SOURCE"`, OrderBy: "name desc", PageSize: 200})
	require.NoError(t, err)
	names := make([]string, 0, len(byName.GetRoles()))
	for _, r := range byName.GetRoles() {
		names = append(names, r.GetName())
	}
	assert.IsDecreasing(t, names)
	_, err = c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{Filter: `kind = "source"`})
	assert.Contains(t, violations(t, err)["filter"], "allowed: RESOURCE_KIND_CONNECTION")
	_, err = c.roles.ListRoles(admin, &telescopev1.ListRolesRequest{OrderBy: "permissions"})
	assert.Contains(t, violations(t, err)["order_by"], "cannot order by permissions")

	owner, err := c.roles.GetRole(admin, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: rbac.RoleSourceOwner})
	require.NoError(t, err)
	assert.ElementsMatch(t, rbac.Roles[rbac.RoleKindSource][rbac.RoleSourceOwner].Permissions, owner.GetPermissions())
	assert.Equal(t, "tlsc-owner", owner.GetSlug())
	assert.Equal(t, "Owner", owner.GetName())
	assert.NotEmpty(t, owner.GetDescription())
	assert.True(t, owner.GetBuiltin())

	_, err = c.roles.GetRole(admin, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: "owner"})
	assert.Equal(t, codes.NotFound, status.Code(err), "the old name is not a slug")
	_, err = c.roles.GetRole(admin, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: "nope"})
	assert.Equal(t, codes.NotFound, status.Code(err))
	assert.Contains(t, violations(t, func() error {
		_, err := c.roles.GetRole(admin, &telescopev1.GetRoleRequest{Slug: "tlsc-owner"})
		return err
	}()), "kind")
}

func TestGRPCGroups_Lifecycle(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)

	g := grpcGroup(t, c, admin, "Site reliability")
	assert.NotEmpty(t, g.GetUid())
	assert.Zero(t, g.GetMemberCount())

	_, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: g.GetSlug(), Name: "again"}})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	got, err := c.groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: g.GetSlug()})
	require.NoError(t, err)
	assert.Equal(t, "Site reliability", got.GetName())

	updated, err := c.groups.UpdateGroup(admin, &telescopev1.UpdateGroupRequest{
		Group:      &telescopev1.Group{Slug: g.GetSlug(), Name: "SRE"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "SRE", updated.GetName())

	assert.Contains(t, violations(t, func() error {
		_, err := c.groups.UpdateGroup(admin, &telescopev1.UpdateGroupRequest{Group: &telescopev1.Group{Slug: g.GetSlug(), Name: ""}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}}})
		return err
	}()), "group.name")

	_, err = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: g.GetSlug()})
	require.NoError(t, err)
	_, err = c.groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: g.GetSlug()})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCGroups_Members(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	robot := grpcServiceAccount(t, s, adminUser.ID)
	g := grpcGroup(t, c, admin, "Members")

	t.Run("one bad member adds nobody", func(t *testing.T) {
		v := violations(t, func() error {
			_, err := c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{
				user(person.Username), account(person.Username), group(g.GetSlug()),
			}})
			return err
		}())
		assert.Contains(t, v, "members[1].name", "the kind must be the real one")
		assert.Contains(t, v, "members[2].kind", "groups do not nest")
		res, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: g.GetSlug()})
		require.NoError(t, err)
		assert.Empty(t, res.GetGroupMembers())
	})

	t.Run("people and accounts join, twice is the same as once", func(t *testing.T) {
		req := &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(person.Username), account(robot.Username)}}
		_, err := c.groups.AddGroupMembers(admin, req)
		require.NoError(t, err)
		first, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: g.GetSlug(), OrderBy: "subject.name"})
		require.NoError(t, err)
		require.Len(t, first.GetGroupMembers(), 2)

		_, err = c.groups.AddGroupMembers(admin, req)
		require.NoError(t, err)
		again, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: g.GetSlug(), OrderBy: "subject.name"})
		require.NoError(t, err)
		require.Len(t, again.GetGroupMembers(), 2)
		for i := range first.GetGroupMembers() {
			assert.Equal(t, first.GetGroupMembers()[i].GetCreateTime().AsTime(), again.GetGroupMembers()[i].GetCreateTime().AsTime())
		}
		kinds := map[string]telescopev1.SubjectKind{}
		for _, m := range again.GetGroupMembers() {
			kinds[m.GetSubject().GetName()] = m.GetSubject().GetKind()
		}
		assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_USER, kinds[person.Username])
		assert.Equal(t, telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, kinds[robot.Username])

		got, err := c.groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: g.GetSlug()})
		require.NoError(t, err)
		assert.Equal(t, int32(2), got.GetMemberCount())
	})

	t.Run("groups of a member", func(t *testing.T) {
		res, err := c.groups.ListGroups(admin, &telescopev1.ListGroupsRequest{Member: account(robot.Username)})
		require.NoError(t, err)
		require.Len(t, res.GetGroups(), 1)
		assert.Equal(t, g.GetSlug(), res.GetGroups()[0].GetSlug())

		none, err := c.groups.ListGroups(admin, &telescopev1.ListGroupsRequest{Member: user("nobody-at-all")})
		require.NoError(t, err)
		assert.Empty(t, none.GetGroups())

		assert.Contains(t, violations(t, func() error {
			_, err := c.groups.ListGroups(admin, &telescopev1.ListGroupsRequest{Member: group(g.GetSlug())})
			return err
		}()), "member.kind")
	})

	t.Run("removing a non-member changes nothing", func(t *testing.T) {
		other := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
		_, err := c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(other.Username)}})
		require.NoError(t, err)
		_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(person.Username)}})
		require.NoError(t, err)
		res, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: g.GetSlug()})
		require.NoError(t, err)
		assert.Len(t, res.GetGroupMembers(), 1)
	})
}

func TestGRPCUsers_InviteAndActivation(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	name := testutil.UniqueUsername(t)

	created, err := c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name, FirstName: "Carol"}})
	require.NoError(t, err)
	t.Cleanup(func() {
		if u, err := s.GetUserByUsername(context.Background(), name); err == nil {
			_ = s.DeleteUser(context.Background(), u.ID)
		}
	})
	assert.Equal(t, "local", created.GetProvider())
	assert.True(t, created.GetActive())
	require.NotNil(t, created.GetInvite())
	assert.NotEmpty(t, created.GetInvite().GetCode(), "the code is shown once, in the create response")
	assert.NotNil(t, created.GetInvite().GetExpireTime())
	require.NotEmpty(t, created.GetUid(), "every reply carries the uid")

	got, err := c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: name})
	require.NoError(t, err)
	require.NotNil(t, got.GetInvite())
	assert.Empty(t, got.GetInvite().GetCode(), "Get never shows the code")
	assert.Equal(t, created.GetUid(), got.GetUid())

	_, err = c.users.CreateUser(admin, &telescopev1.CreateUserRequest{User: &telescopev1.User{Username: name}})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	again, err := c.users.RegenerateInvite(admin, &telescopev1.RegenerateInviteRequest{Username: name})
	require.NoError(t, err)
	assert.NotEmpty(t, again.GetInvite().GetCode())
	assert.NotEqual(t, created.GetInvite().GetCode(), again.GetInvite().GetCode())
	assert.Equal(t, created.GetUid(), again.GetUid())

	off, err := c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: name, Active: false})
	require.NoError(t, err)
	assert.False(t, off.GetActive())
	assert.Equal(t, created.GetUid(), off.GetUid())

	_, err = c.users.SetUserActive(admin, &telescopev1.SetUserActiveRequest{Username: adminUser.Username, Active: false})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	require.NotNil(t, errorInfo(err))
	assert.Equal(t, telescopev1.ErrorReason_CANNOT_ACT_ON_SELF.String(), errorInfo(err).GetReason())

	robot := grpcServiceAccount(t, s, adminUser.ID)
	_, err = c.users.GetUser(admin, &telescopev1.GetUserRequest{Username: robot.Username})
	assert.Equal(t, codes.NotFound, status.Code(err), "service accounts are not users here")

	list, err := c.users.ListUsers(admin, &telescopev1.ListUsersRequest{Filter: `username = "` + name + `"`})
	require.NoError(t, err)
	require.Len(t, list.GetUsers(), 1)
	assert.Empty(t, list.GetUsers()[0].GetInvite().GetCode())
	assert.Equal(t, created.GetUid(), list.GetUsers()[0].GetUid())
}

func TestGRPCAccess_EveryObjectAndSubject(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	robot := grpcServiceAccount(t, s, adminUser.ID)
	target := grpcServiceAccount(t, s, adminUser.ID)
	g := grpcGroup(t, c, admin, "Access")

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	type object struct {
		name  string
		roles string
		grant func(sub *telescopev1.Subject, role string) *telescopev1.GrantRoleRequest
	}
	objects := []object{
		{"global", rbac.RoleGlobalSourceManager, func(sub *telescopev1.Subject, role string) *telescopev1.GrantRoleRequest {
			return &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: sub, Role: role}
		}},
		{"source", rbac.RoleSourceViewer, func(sub *telescopev1.Subject, role string) *telescopev1.GrantRoleRequest {
			return &telescopev1.GrantRoleRequest{Resource: sourceResource(srcSlug), Subject: sub, Role: role}
		}},
		{"connection", rbac.RoleConnectionViewer, func(sub *telescopev1.Subject, role string) *telescopev1.GrantRoleRequest {
			return &telescopev1.GrantRoleRequest{Resource: connectionResource(connSlug), Subject: sub, Role: role}
		}},
		{"service_account", rbac.RoleServiceAccountOwner, func(sub *telescopev1.Subject, role string) *telescopev1.GrantRoleRequest {
			return &telescopev1.GrantRoleRequest{Resource: serviceAccountResource(target.Username), Subject: sub, Role: role}
		}},
	}
	subjects := []*telescopev1.Subject{user(person.Username), group(g.GetSlug()), account(robot.Username)}

	for _, o := range objects {
		t.Run(o.name, func(t *testing.T) {
			for _, sub := range subjects {
				req := o.grant(sub, o.roles)
				first, err := c.access.GrantRole(admin, req)
				require.NoError(t, err, "%s on %s", sub, o.name)
				assert.Equal(t, sub.GetName(), first.GetSubject().GetName())
				assert.Equal(t, sub.GetKind(), first.GetSubject().GetKind())
				require.NotNil(t, first.GetCreateTime())
				assert.Equal(t, req.GetResource().GetKind(), first.GetResource().GetKind())
				assert.Equal(t, req.GetResource().GetName(), first.GetResource().GetName())

				again, err := c.access.GrantRole(admin, req)
				require.NoError(t, err)
				assert.Equal(t, first.GetCreateTime().AsTime(), again.GetCreateTime().AsTime(), "a repeated grant returns the binding as it was")
			}

			list := listRequestFor(o.grant(nil, ""))
			list.Subject = user(person.Username)
			res, err := c.access.ListRoleBindings(admin, list)
			require.NoError(t, err)
			assert.Equal(t, []string{"SUBJECT_KIND_USER/" + person.Username + ":" + o.roles}, bindingKeys(res.GetRoleBindings()))

			for _, sub := range subjects {
				rev := revokeRequestFor(o.grant(sub, o.roles))
				_, err := c.access.RevokeRole(admin, rev)
				require.NoError(t, err)
				_, err = c.access.RevokeRole(admin, rev)
				require.NoError(t, err, "revoking what is not held is OK")
			}
			res, err = c.access.ListRoleBindings(admin, list)
			require.NoError(t, err)
			assert.Empty(t, res.GetRoleBindings())
		})
	}

	t.Run("wrong input", func(t *testing.T) {
		v := violations(t, func() error {
			_, err := c.access.GrantRole(admin, objects[1].grant(user(person.Username), "tlsc-admin"))
			return err
		}())
		assert.Contains(t, v, "role", "a global role is not a source role")
		v = violations(t, func() error {
			_, err := c.access.GrantRole(admin, objects[1].grant(user("no-such-person"), rbac.RoleSourceViewer))
			return err
		}())
		assert.Contains(t, v, "subject.name")
		v = violations(t, func() error {
			_, err := c.access.GrantRole(admin, objects[0].grant(&telescopev1.Subject{Name: person.Username}, rbac.RoleGlobalSourceManager))
			return err
		}())
		assert.Contains(t, v, "subject.kind")
		v = violations(t, func() error {
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Subject: user(person.Username), Role: rbac.RoleGlobalSourceManager})
			return err
		}())
		assert.Contains(t, v, "resource.kind")
		v = violations(t, func() error {
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: sourceResource(""), Subject: user(person.Username), Role: rbac.RoleSourceViewer})
			return err
		}())
		assert.Contains(t, v, "resource.name")
		v = violations(t, func() error {
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
				Resource: &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Name: "x"}, Subject: user(person.Username), Role: rbac.RoleGlobalSourceManager,
			})
			return err
		}())
		assert.Contains(t, v, "resource.name", "the global resource has no name")
	})
}

func listRequestFor(g *telescopev1.GrantRoleRequest) *telescopev1.ListRoleBindingsRequest {
	return &telescopev1.ListRoleBindingsRequest{Resource: g.GetResource()}
}

func revokeRequestFor(g *telescopev1.GrantRoleRequest) *telescopev1.RevokeRoleRequest {
	return &telescopev1.RevokeRoleRequest{Resource: g.GetResource(), Subject: g.GetSubject(), Role: g.GetRole()}
}

func TestGRPCAccess_HiddenAndForbidden(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	viewer, viewerCtx := grpcNobody(t, s)

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c.grpcClients, admin, connSlug)
	dropSource(t, c.grpcClients, admin, srcSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)
	list := &telescopev1.ListRoleBindingsRequest{Resource: sourceResource(srcSlug)}

	_, err = c.access.ListRoleBindings(viewerCtx, list)
	assert.Equal(t, codes.NotFound, status.Code(err), "an object the caller cannot see looks missing")

	_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
		Resource: sourceResource(srcSlug), Subject: user(viewer.Username), Role: rbac.RoleSourceViewer,
	})
	require.NoError(t, err)
	_, err = c.access.ListRoleBindings(viewerCtx, list)
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "a visible object without grant is forbidden")
	_, err = c.access.GrantRole(viewerCtx, &telescopev1.GrantRoleRequest{
		Resource: sourceResource(srcSlug), Subject: user(viewer.Username), Role: rbac.RoleSourceOwner,
	})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	_, err = c.access.ListRoleBindings(viewerCtx, &telescopev1.ListRoleBindingsRequest{Resource: globalResource()})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestGRPCAccess_MixedListPagesWithoutGaps(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	name := testutil.UniqueSlug(t, "same")
	person := testutil.CreateLocalUser(t, s, name, "p@ssword12")
	robot := grpcServiceAccount(t, s, adminUser.ID)
	g, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: name, Name: name}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: g.GetSlug()}) })

	connSlug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c.grpcClients, admin, connSlug)
	_, err = c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	for _, sub := range []*telescopev1.Subject{user(person.Username), group(g.GetSlug()), account(robot.Username)} {
		for _, role := range []string{rbac.RoleConnectionViewer, rbac.RoleConnectionEditor} {
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
				Resource: connectionResource(connSlug), Subject: sub, Role: role,
			})
			require.NoError(t, err)
		}
	}

	full, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: connectionResource(connSlug)})
	require.NoError(t, err)
	for _, size := range []int32{1, 2} {
		var paged []string
		token := ""
		for {
			res, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{
				Resource: connectionResource(connSlug), PageSize: size, PageToken: token,
			})
			require.NoError(t, err)
			paged = append(paged, bindingKeys(res.GetRoleBindings())...)
			if token = res.GetNextPageToken(); token == "" {
				break
			}
		}
		assert.Equal(t, bindingKeys(full.GetRoleBindings()), paged, "page size %d", size)
	}
	assert.Equal(t, int32(len(full.GetRoleBindings())), full.GetTotalSize())
	assert.GreaterOrEqual(t, len(full.GetRoleBindings()), 7, "owner, plus two roles for each of three subjects")

	groups, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{
		Resource: connectionResource(connSlug), Filter: `subject.kind = "SUBJECT_KIND_GROUP"`,
	})
	require.NoError(t, err)
	assert.Len(t, groups.GetRoleBindings(), 2)

	_, err = c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{
		Resource: connectionResource(connSlug), PageSize: 1, PageToken: full.GetNextPageToken(),
		Filter: `subject.kind = "SUBJECT_KIND_USER"`,
	})
	if full.GetNextPageToken() != "" {
		assert.Equal(t, codes.InvalidArgument, status.Code(err), "a token from another filter is refused")
	}
}

func TestGRPCAccess_SortByNameIsBySlug(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	prefix := testutil.UniqueSlug(t, "ord")
	var created []string
	for _, g := range []struct{ slug, name string }{{prefix + "-a", "Zulu"}, {prefix + "-b", "Alpha"}} {
		res, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: g.slug, Name: g.name}})
		require.NoError(t, err)
		created = append(created, res.GetSlug())
		t.Cleanup(func() { _, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: res.GetSlug()}) })
	}
	connSlug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c.grpcClients, admin, connSlug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	for _, slug := range created {
		_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
			Resource: connectionResource(connSlug), Subject: group(slug), Role: rbac.RoleConnectionViewer,
		})
		require.NoError(t, err)
	}
	for _, filter := range []string{"", `subject.kind = "SUBJECT_KIND_GROUP"`} {
		res, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{
			Resource: connectionResource(connSlug), Filter: filter, OrderBy: "subject.name",
		})
		require.NoError(t, err)
		var groups []string
		for _, b := range res.GetRoleBindings() {
			if b.GetSubject().GetKind() == telescopev1.SubjectKind_SUBJECT_KIND_GROUP {
				groups = append(groups, b.GetSubject().GetName())
			}
		}
		assert.Equal(t, created, groups, "filter %q: subject.name is the slug, not the group display name", filter)
	}
}

func TestGRPCAccess_GlobalRoleForAServiceAccount(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	robot := grpcServiceAccount(t, s, adminUser.ID)

	_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
		Resource: globalResource(), Subject: account(robot.Username), Role: rbac.RoleGlobalConnectionManager,
	})
	require.NoError(t, err)

	robotCtx := testutil.WithBearer(context.Background(), issueToken(t, s, robot.ID, store.APITokenModeFull, nil))
	who, err := c.ident.WhoAmi(robotCtx, &telescopev1.WhoAmiRequest{})
	require.NoError(t, err)
	assert.Contains(t, who.GetPermissions(), rbac.PermGlobalCreateConnection)
}

func TestGRPCAccess_CycleIsRefused(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	a := grpcServiceAccount(t, s, adminUser.ID)
	b := grpcServiceAccount(t, s, adminUser.ID)

	_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
		Resource: serviceAccountResource(a.Username), Subject: account(b.Username), Role: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{
		Resource: serviceAccountResource(b.Username), Subject: account(a.Username), Role: rbac.RoleServiceAccountOwner,
	})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err), "%v", err)
	require.NotNil(t, errorInfo(err))
	assert.Equal(t, telescopev1.ErrorReason_ROLE_CYCLE.String(), errorInfo(err).GetReason())
}

func TestGRPCAccess_ScopedTokenStaysInItsScope(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, _ := grpcAdmin(t, s)
	scoped := testutil.WithBearer(context.Background(), issueToken(t, s, adminUser.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermGlobalCreateSource}}))

	_, err := c.groups.ListGroups(scoped, &telescopev1.ListGroupsRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "the admin may manage RBAC, the token may not")
	_, err = c.roles.ListRoles(scoped, &telescopev1.ListRolesRequest{})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestGRPCGroupsAndBindings_FilterByEveryField(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	slug := testutil.UniqueSlug(t, "fgrp")
	_, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: "Filtered"}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: slug}) })
	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: slug, Members: []*telescopev1.Subject{user(person.Username)}})
	require.NoError(t, err)
	grp, err := c.groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: slug})
	require.NoError(t, err)
	require.Equal(t, int32(1), grp.GetMemberCount())
	listGroups := func(filter string) ([]*telescopev1.Group, error) {
		res, err := c.groups.ListGroups(admin, &telescopev1.ListGroupsRequest{Filter: filter, PageSize: 200})
		return res.GetGroups(), err
	}
	filteringtest.FindsByEveryField(t, rbacdomain.GroupFilter, grp, listGroups, func(a, b *telescopev1.Group) bool { return a.GetSlug() == b.GetSlug() })

	members, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: slug})
	require.NoError(t, err)
	require.Len(t, members.GetGroupMembers(), 1)
	listMembers := func(filter string) ([]*telescopev1.GroupMember, error) {
		res, err := c.groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: slug, Filter: filter})
		return res.GetGroupMembers(), err
	}
	sameMember := func(a, b *telescopev1.GroupMember) bool { return a.GetSubject().GetName() == b.GetSubject().GetName() }
	filteringtest.FindsByEveryField(t, rbacdomain.GroupMemberFilter, members.GetGroupMembers()[0], listMembers, sameMember)

	connSlug := testutil.UniqueSlug(t, "fbconn")
	dropConnection(t, c.grpcClients, admin, connSlug)
	_, err = c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Bindings")})
	require.NoError(t, err)
	granted, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: connectionResource(connSlug), Subject: group(slug), Role: rbac.RoleConnectionViewer})
	require.NoError(t, err)
	sameBinding := func(a, b *telescopev1.RoleBinding) bool {
		return a.GetRole() == b.GetRole() && a.GetSubject().GetName() == b.GetSubject().GetName() &&
			a.GetResource().GetKind() == b.GetResource().GetKind() && a.GetResource().GetName() == b.GetResource().GetName()
	}
	onConn := func(filter string) ([]*telescopev1.RoleBinding, error) {
		res, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: connectionResource(connSlug), Filter: filter})
		return res.GetRoleBindings(), err
	}
	filteringtest.FindsByEveryField(t, rolebinding.Filter(store.RoleBindingObjectConnection), granted, onConn, sameBinding)

	ofGroup := func(filter string) ([]*telescopev1.RoleBinding, error) {
		res, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Subject: group(slug), Filter: filter})
		return res.GetRoleBindings(), err
	}
	filteringtest.FindsByEveryField(t, rolebinding.SubjectFilter(rolebinding.Subject{Kind: "group", Name: slug}), granted, ofGroup, sameBinding)

	got, err := onConn(`subject.kind = "SUBJECT_KIND_GROUP" and role = "tlsc-viewer"`)
	require.NoError(t, err)
	assert.Len(t, got, 1)
	got, err = ofGroup(`resource.kind = "RESOURCE_KIND_SOURCE"`)
	require.NoError(t, err)
	assert.Empty(t, got)
	used, err := listGroups(`member_count > 0 and slug = "` + slug + `"`)
	require.NoError(t, err)
	assert.Len(t, used, 1)

	_, err = c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: connectionResource(connSlug), Filter: `subject = "x"`})
	assert.Contains(t, violations(t, err)["filter"], `unknown field "subject"`)
	_, err = c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: connectionResource(connSlug), Filter: `subject.kind = "group"`})
	assert.Contains(t, violations(t, err)["filter"], "allowed: SUBJECT_KIND_GROUP")
	_, err = c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Subject: group(slug), OrderBy: "resource.name desc"})
	assert.NoError(t, err)
}

func owner(t *testing.T, c rbacClients, ctx context.Context) *telescopev1.Role {
	t.Helper()
	r, err := c.roles.GetRole(ctx, &telescopev1.GetRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SOURCE, Slug: rbac.RoleSourceOwner})
	require.NoError(t, err)
	return r
}
