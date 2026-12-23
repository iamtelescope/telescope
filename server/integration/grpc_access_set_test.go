package integration

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const otherUID = "00000000-0000-4000-8000-000000000000"

func accessConnection(t *testing.T, c rbacClients, admin context.Context) string {
	t.Helper()
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c.grpcClients, admin, slug)
	_, err := c.conns.CreateConnection(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Prod")})
	require.NoError(t, err)
	return slug
}

func listBindings(t *testing.T, c rbacClients, ctx context.Context, res *telescopev1.Resource) *telescopev1.ListRoleBindingsResponse {
	t.Helper()
	out, err := c.access.ListRoleBindings(ctx, &telescopev1.ListRoleBindingsRequest{Resource: res, PageSize: 200})
	require.NoError(t, err)
	return out
}

func requireStatus(t *testing.T, err error, code codes.Code, reason telescopev1.ErrorReason) {
	t.Helper()
	require.Error(t, err)
	assert.Equal(t, code, status.Code(err), err)
	assert.Equal(t, reason.String(), reasonOf(err), err)
}

func TestGRPCAccess_AGrantHasAUIDAndRequireNewNeverTakesAnExistingOne(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	res := connectionResource(accessConnection(t, c, admin))
	grant := &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer, RequireNew: true}

	first, err := c.access.GrantRole(admin, grant)
	require.NoError(t, err)
	assert.Len(t, first.GetUid(), 36)

	_, err = c.access.GrantRole(admin, grant)
	requireStatus(t, err, codes.AlreadyExists, telescopev1.ErrorReason_ALREADY_EXISTS)

	again, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer})
	require.NoError(t, err)
	assert.Equal(t, first.GetUid(), again.GetUid(), "without require_new the existing grant comes back")

	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer, Uid: otherUID})
	require.NoError(t, err)
	assert.Contains(t, bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+rbac.RoleConnectionViewer,
		"a revoke with another uid takes nothing")

	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer, Uid: first.GetUid()})
	require.NoError(t, err)
	assert.NotContains(t, bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+rbac.RoleConnectionViewer)

	renewed, err := c.access.GrantRole(admin, grant)
	require.NoError(t, err)
	assert.NotEqual(t, first.GetUid(), renewed.GetUid(), "a grant made again is a new grant")

	filtered, err := c.access.ListRoleBindings(admin, &telescopev1.ListRoleBindingsRequest{Resource: res, Filter: `uid = "` + renewed.GetUid() + `"`})
	require.NoError(t, err)
	assert.Equal(t, []string{"SUBJECT_KIND_USER/" + bob.Username + ":" + rbac.RoleConnectionViewer}, bindingKeys(filtered.GetRoleBindings()))
}

func TestGRPCAccess_TwoRequireNewGrantsAtOnceGiveOneGrant(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	res := connectionResource(accessConnection(t, c, admin))

	const callers = 8
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Go(func() {
			_, errs[i] = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionEditor, RequireNew: true})
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		assert.Equal(t, codes.AlreadyExists, status.Code(err), err)
	}
	assert.Equal(t, 1, ok)
}

func TestGRPCAccess_SetRoleBindingsMakesTheListExact(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	carol := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	res := connectionResource(accessConnection(t, c, admin))
	_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(carol.Username), Role: rbac.RoleConnectionViewer})
	require.NoError(t, err)

	before := listBindings(t, c, admin, res)
	require.NotEmpty(t, before.GetRevision())
	ownerKey := "SUBJECT_KIND_USER/" + adminUser.Username + ":" + rbac.RoleConnectionOwner
	require.Contains(t, bindingKeys(before.GetRoleBindings()), ownerKey)

	want := []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
		{Subject: user(bob.Username), Role: rbac.RoleConnectionEditor},
	}
	plan, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want, Revision: before.GetRevision(), ValidateOnly: true})
	require.NoError(t, err)
	assert.Equal(t, before.GetRevision(), plan.GetRevision())
	assert.Equal(t, []string{"SUBJECT_KIND_USER/" + bob.Username + ":" + rbac.RoleConnectionEditor}, bindingKeys(plan.GetGranted()))
	assert.Empty(t, plan.GetGranted()[0].GetUid())
	assert.Equal(t, []string{"SUBJECT_KIND_USER/" + carol.Username + ":" + rbac.RoleConnectionViewer}, bindingKeys(plan.GetRevoked()))
	assert.ElementsMatch(t, bindingKeys(before.GetRoleBindings()), bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()), "validate_only changes nothing")

	done, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want, Revision: before.GetRevision()})
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{ownerKey, "SUBJECT_KIND_USER/" + bob.Username + ":" + rbac.RoleConnectionEditor}, bindingKeys(done.GetRoleBindings()))
	assert.Len(t, done.GetGranted()[0].GetUid(), 36)
	after := listBindings(t, c, admin, res)
	assert.Equal(t, done.GetRevision(), after.GetRevision())
	assert.NotEqual(t, before.GetRevision(), after.GetRevision())
	assert.ElementsMatch(t, bindingKeys(done.GetRoleBindings()), bindingKeys(after.GetRoleBindings()))

	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want, Revision: before.GetRevision()})
	requireStatus(t, err, codes.Aborted, telescopev1.ErrorReason_REVISION_MISMATCH)

	same, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want, Revision: after.GetRevision()})
	require.NoError(t, err)
	assert.Empty(t, same.GetGranted())
	assert.Empty(t, same.GetRevoked())
	assert.Equal(t, after.GetRevision(), same.GetRevision(), "the same list again changes nothing")

	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: append(want, want[1])})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), err)

	tooMany := make([]*telescopev1.RoleBindingEntry, rolebinding.MaxSetEntries+1)
	for i := range tooMany {
		tooMany[i] = want[0]
	}
	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: tooMany})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), err)
	assert.Equal(t, after.GetRevision(), listBindings(t, c, admin, res).GetRevision(), "a refused call changes nothing")
}

func TestGRPCAccess_SetRoleBindingsTakesMoreThanAPageOfBindings(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	res := connectionResource(accessConnection(t, c, admin))
	want := []*telescopev1.RoleBindingEntry{{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner}}
	for range 250 {
		slug := testutil.UniqueSlug(t, "grp")
		_, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: slug}})
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: slug})
		})
		want = append(want, &telescopev1.RoleBindingEntry{Subject: group(slug), Role: rbac.RoleConnectionViewer})
	}
	out, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want})
	require.NoError(t, err)
	assert.Len(t, out.GetGranted(), 250)
	assert.Len(t, out.GetRoleBindings(), 251)
}

func TestGRPCAccess_SetRoleBindingsRefusesToLockTheCallerOut(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	carol := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	asCarol := testutil.WithBearer(context.Background(), issueToken(t, s, carol.ID, store.APITokenModeFull, nil))
	res := connectionResource(accessConnection(t, c, admin))
	_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(carol.Username), Role: rbac.RoleConnectionOwner})
	require.NoError(t, err)
	before := listBindings(t, c, admin, res)

	_, err = c.access.SetRoleBindings(asCarol, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
	}})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS)
	assert.Equal(t, before.GetRevision(), listBindings(t, c, admin, res).GetRevision())

	g := grpcGroup(t, c, admin, "Owners")
	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(carol.Username)}})
	require.NoError(t, err)
	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
		{Subject: group(g.GetSlug()), Role: rbac.RoleConnectionOwner},
	}})
	require.NoError(t, err)
	through := listBindings(t, c, admin, res)

	_, err = c.access.SetRoleBindings(asCarol, &telescopev1.SetRoleBindingsRequest{Resource: res, Revision: through.GetRevision(), RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
	}})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS)
	assert.Equal(t, through.GetRevision(), listBindings(t, c, admin, res).GetRevision())

	_, err = c.access.SetRoleBindings(asCarol, &telescopev1.SetRoleBindingsRequest{Resource: res, Revision: through.GetRevision(), ValidateOnly: true, RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
	}})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS)
}

func TestGRPCAccess_SetGlobalRoleBindingsKeepsTheCallersOwnAccess(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	current := listBindings(t, c, admin, globalResource())
	keep := make([]*telescopev1.RoleBindingEntry, 0, len(current.GetRoleBindings()))
	for _, b := range current.GetRoleBindings() {
		keep = append(keep, &telescopev1.RoleBindingEntry{Subject: b.GetSubject(), Role: b.GetRole()})
	}
	plan, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: globalResource(), RoleBindings: keep, Revision: current.GetRevision(), ValidateOnly: true})
	require.NoError(t, err)
	assert.Empty(t, plan.GetGranted())
	assert.Empty(t, plan.GetRevoked())

	_, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: globalResource(), Revision: current.GetRevision(), ValidateOnly: true})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS)
}

func listMembers(t *testing.T, c rbacClients, ctx context.Context, slug string) *telescopev1.ListGroupMembersResponse {
	t.Helper()
	out, err := c.groups.ListGroupMembers(ctx, &telescopev1.ListGroupMembersRequest{Group: slug, PageSize: 200})
	require.NoError(t, err)
	return out
}

func memberNames(ms []*telescopev1.GroupMember) []string {
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.GetSubject().GetName())
	}
	return out
}

func TestGRPCGroups_AMembershipHasAUIDAndSetGroupMembersMakesTheListExact(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	g := grpcGroup(t, c, admin, "Team")
	assert.False(t, g.GetOidcManaged())

	added, err := c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(alice.Username)}, RequireNew: true})
	require.NoError(t, err)
	require.Len(t, added.GetGroupMembers(), 1)
	aliceUID := added.GetGroupMembers()[0].GetUid()
	assert.Len(t, aliceUID, 36)

	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username), user(alice.Username)}, RequireNew: true})
	requireStatus(t, err, codes.AlreadyExists, telescopev1.ErrorReason_ALREADY_EXISTS)
	assert.Equal(t, []string{alice.Username}, memberNames(listMembers(t, c, admin, g.GetSlug()).GetGroupMembers()), "nobody is added when one is already there")

	_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(alice.Username)}, Uids: []string{otherUID}})
	require.NoError(t, err)
	before := listMembers(t, c, admin, g.GetSlug())
	assert.Equal(t, []string{alice.Username}, memberNames(before.GetGroupMembers()), "a remove with another uid takes nobody")
	assert.Equal(t, aliceUID, before.GetGroupMembers()[0].GetUid())

	plan, err := c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username)}, Revision: before.GetRevision(), ValidateOnly: true})
	require.NoError(t, err)
	assert.Equal(t, []string{bob.Username}, memberNames(plan.GetAdded()))
	assert.Empty(t, plan.GetAdded()[0].GetUid())
	assert.Equal(t, []string{alice.Username}, memberNames(plan.GetRemoved()))
	assert.Equal(t, before.GetRevision(), plan.GetRevision())
	assert.Equal(t, before.GetRevision(), listMembers(t, c, admin, g.GetSlug()).GetRevision(), "validate_only changes nothing")

	done, err := c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username)}, Revision: before.GetRevision()})
	require.NoError(t, err)
	assert.Equal(t, []string{bob.Username}, memberNames(done.GetGroupMembers()))
	after := listMembers(t, c, admin, g.GetSlug())
	assert.Equal(t, done.GetRevision(), after.GetRevision())
	assert.Equal(t, []string{bob.Username}, memberNames(after.GetGroupMembers()))

	_, err = c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(alice.Username)}, Revision: before.GetRevision()})
	requireStatus(t, err, codes.Aborted, telescopev1.ErrorReason_REVISION_MISMATCH)

	_, err = c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username), user(bob.Username)}})
	assert.Equal(t, codes.InvalidArgument, status.Code(err), err)
	assert.Equal(t, after.GetRevision(), listMembers(t, c, admin, g.GetSlug()).GetRevision())
}

func TestGRPCGroups_SetGroupMembersRefusesAGroupFromOIDC(t *testing.T) {
	s := requireStore(t)
	mapped := testutil.UniqueSlug(t, "grp")
	g := testutil.NewGRPC(t, s, rbacdomain.MappedGroup{Slug: mapped, Provider: "oidc:okta"})
	groups := telescopev1.NewGroupServiceClient(g.Conn)
	_, admin := grpcAdmin(t, s)
	created, err := groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: mapped, Name: "From OIDC"}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: mapped}) })
	assert.True(t, created.GetOidcManaged())
	got, err := groups.GetGroup(admin, &telescopev1.GetGroupRequest{Slug: mapped})
	require.NoError(t, err)
	assert.True(t, got.GetOidcManaged())

	_, err = groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: mapped})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_OIDC_MANAGED_GROUP)
}

func TestGRPCAccess_TheGoClientReadsTheAnswerOfTheLargestSet(t *testing.T) {
	s := requireStore(t)
	c, err := client.New(testutil.NewGRPC(t, s).Server.Addr(), client.WithInsecure())
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	adminUser, admin := grpcAdmin(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	_, err = c.Connections.Create(admin, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Large")})
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Connections.Delete(admin, &telescopev1.DeleteConnectionRequest{Slug: slug}) })
	prefix := testutil.UniqueUsername(t) + "-with-a-long-name-"
	db := pool(t, s).Pool()
	t.Cleanup(func() {
		_, _ = db.Exec(context.Background(), `DELETE FROM users WHERE username LIKE $1`, prefix+"%")
	})
	_, err = db.Exec(context.Background(), `
		INSERT INTO users (username, provider, provider_user_id) SELECT $1::text || i, 'oidc:large', $1::text || i FROM generate_series(1, $2::int) i
	`, prefix, rolebinding.MaxSetEntries-1)
	require.NoError(t, err)

	set := func(role string) *telescopev1.SetRoleBindingsResponse {
		t.Helper()
		want := []*telescopev1.RoleBindingEntry{{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner}}
		for i := 1; i < rolebinding.MaxSetEntries; i++ {
			want = append(want, &telescopev1.RoleBindingEntry{Subject: user(prefix + strconv.Itoa(i)), Role: role})
		}
		out, err := c.Access.Set(admin, &telescopev1.SetRoleBindingsRequest{Resource: connectionResource(slug), RoleBindings: want})
		require.NoError(t, err)
		return out
	}
	set(rbac.RoleConnectionViewer)
	out := set(rbac.RoleConnectionUser)
	assert.Len(t, out.GetRoleBindings(), rolebinding.MaxSetEntries)
	assert.Len(t, out.GetRevoked(), rolebinding.MaxSetEntries-1)
	size := proto.Size(out)
	t.Logf("the answer is %d bytes", size)
	assert.Greater(t, size, 4<<20, "larger than the default of gRPC")
	assert.Less(t, size, 16<<20, "well under the limit of the client")
}

func TestGRPCGroups_OnlyTheProviderMovesItsUsersInAMappedGroup(t *testing.T) {
	s := requireStore(t)
	mapped := testutil.UniqueSlug(t, "grp")
	g := testutil.NewGRPC(t, s, rbacdomain.MappedGroup{Slug: mapped, Provider: "oidc:okta"})
	groups := telescopev1.NewGroupServiceClient(g.Conn)
	adminUser, admin := grpcAdmin(t, s)
	_, err := groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: mapped, Name: "From OIDC"}})
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: mapped}) })
	fromProvider := func(provider string) store.User {
		sub := testutil.UniqueUsername(t)
		u, err := s.CreateUser(context.Background(), store.CreateUserParams{Username: sub, IsActive: true, Provider: provider, ProviderUserID: &sub})
		require.NoError(t, err)
		t.Cleanup(func() { _ = s.DeleteUser(context.Background(), u.ID) })
		return u
	}
	okta, other := fromProvider("oidc:okta"), fromProvider("oidc:other")
	local := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa := grpcServiceAccount(t, s, adminUser.ID)
	account := &telescopev1.Subject{Kind: telescopev1.SubjectKind_SUBJECT_KIND_SERVICE_ACCOUNT, Name: sa.Username}
	add := func(members ...*telescopev1.Subject) error {
		_, err := groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: mapped, Members: members})
		return err
	}
	remove := func(members ...*telescopev1.Subject) error {
		_, err := groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: mapped, Members: members})
		return err
	}

	requireStatus(t, add(user(okta.Username)), codes.FailedPrecondition, telescopev1.ErrorReason_OIDC_MANAGED_GROUP)
	requireStatus(t, add(user(local.Username), user(okta.Username)), codes.FailedPrecondition, telescopev1.ErrorReason_OIDC_MANAGED_GROUP)
	members, err := groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: mapped})
	require.NoError(t, err)
	assert.Empty(t, members.GetGroupMembers(), "a refused call adds nobody")
	require.NoError(t, add(user(local.Username), user(other.Username), account), "the provider does not own these")
	require.NoError(t, remove(user(local.Username), user(other.Username), account))

	row, err := s.GetGroupBySlug(context.Background(), mapped)
	require.NoError(t, err)
	require.NoError(t, s.AddUsersToGroup(context.Background(), row.ID, []int64{okta.ID}))
	requireStatus(t, remove(user(okta.Username)), codes.FailedPrecondition, telescopev1.ErrorReason_OIDC_MANAGED_GROUP)
	members, err = groups.ListGroupMembers(admin, &telescopev1.ListGroupMembersRequest{Group: mapped})
	require.NoError(t, err)
	assert.Equal(t, []string{okta.Username}, memberNames(members.GetGroupMembers()))
}

func TestGRPCGroups_SetGroupMembersShowsMembersOnlyToWhoCanReadThem(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	g := grpcGroup(t, c, admin, "Team")
	_, err := c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(alice.Username)}})
	require.NoError(t, err)
	manageOnly := testutil.WithBearer(context.Background(), issueToken(t, s, adminUser.ID, store.APITokenModeScoped, nil, globalScope(rbac.PermGlobalManageMembersGroup)))

	_, err = c.groups.ListGroupMembers(manageOnly, &telescopev1.ListGroupMembersRequest{Group: g.GetSlug()})
	require.Equal(t, codes.PermissionDenied, status.Code(err), err)

	plan, err := c.groups.SetGroupMembers(manageOnly, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), ValidateOnly: true})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), err)
	assert.Empty(t, plan.GetRemoved(), "no member is shown")
	assert.Equal(t, []string{alice.Username}, memberNames(listMembers(t, c, admin, g.GetSlug()).GetGroupMembers()))
}

func TestGRPCGroups_SetGroupMembersRefusesToTakeTheCallersCoverageOfTheGroup(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	dana := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	asDana := testutil.WithBearer(context.Background(), issueToken(t, s, dana.ID, store.APITokenModeFull, nil))
	role := testutil.UniqueSlug(t, "members")
	_, err := c.roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
		Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Slug: role, Name: "Members",
		Permissions: []string{rbac.PermGlobalReadGroup, rbac.PermGlobalManageMembersGroup},
	}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: globalResource(), Subject: user(dana.Username), Role: role})
		_, _ = c.roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_GLOBAL, Slug: role})
	})
	_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: user(dana.Username), Role: role})
	require.NoError(t, err)
	g := grpcGroup(t, c, admin, "Viewers")
	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(dana.Username)}})
	require.NoError(t, err)
	_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: connectionResource(accessConnection(t, c, admin)), Subject: group(g.GetSlug()), Role: rbac.RoleConnectionViewer})
	require.NoError(t, err)
	before := listMembers(t, c, admin, g.GetSlug())

	for _, validateOnly := range []bool{true, false} {
		_, err = c.groups.SetGroupMembers(asDana, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username)}, ValidateOnly: validateOnly})
		requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_LOSES_ACCESS)
		assert.Equal(t, before.GetRevision(), listMembers(t, c, admin, g.GetSlug()).GetRevision())
	}

	_, err = c.groups.SetGroupMembers(asDana, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(dana.Username), user(bob.Username)}})
	require.NoError(t, err, "a list that keeps the caller in the group goes")
}

func TestGRPCAccess_ARevokeWaitsForAGrantMadeMeanwhileAndSeesItsManager(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	slug := accessConnection(t, c, admin)
	conn, err := s.GetConnectionBySlug(context.Background(), slug)
	require.NoError(t, err)
	key := store.RoleBindingKey{ObjectID: conn.ID, UserID: &bob.ID, Role: rbac.RoleConnectionViewer}

	revoked := make(chan error, 1)
	err = s.WithTx(context.Background(), func(tx store.Store) error {
		row, _, err := tx.GrantRoleBinding(context.Background(), store.RoleBindingObjectConnection, key)
		if err != nil {
			return err
		}
		if err := tx.SetRoleBindingManagedBy(context.Background(), store.RoleBindingObjectConnection, row.UID, "terraform"); err != nil {
			return err
		}
		go func() {
			_, err := c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: connectionResource(slug), Subject: user(bob.Username), Role: rbac.RoleConnectionViewer})
			revoked <- err
		}()
		time.Sleep(500 * time.Millisecond)
		return nil
	})
	require.NoError(t, err)

	requireStatus(t, <-revoked, codes.FailedPrecondition, telescopev1.ErrorReason_MANAGED_ELSEWHERE)
	assert.Contains(t, bindingKeys(listBindings(t, c, admin, connectionResource(slug)).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+rbac.RoleConnectionViewer,
		"the managed grant made meanwhile stays")
}

func TestGRPCAccess_SetRoleBindingsNeedsOneDatabaseConnection(t *testing.T) {
	requireStore(t)
	s := testutil.OpenTestStoreWithPool(t, 1)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	res := connectionResource(accessConnection(t, c, admin))

	ctx, cancel := context.WithTimeout(admin, 10*time.Second)
	defer cancel()
	_, err := c.access.SetRoleBindings(ctx, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: []*telescopev1.RoleBindingEntry{
		{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
		{Subject: user(bob.Username), Role: rbac.RoleConnectionViewer},
	}})
	require.NoError(t, err)
}

func TestGRPCAccess_AUIDInCapitalsStillNamesTheGrantAndTheMembership(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	res := connectionResource(accessConnection(t, c, admin))
	granted, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer})
	require.NoError(t, err)

	_, err = c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionViewer, Uid: strings.ToUpper(granted.GetUid())})
	require.NoError(t, err)
	assert.NotContains(t, bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+rbac.RoleConnectionViewer)

	g := grpcGroup(t, c, admin, "Team")
	added, err := c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username)}})
	require.NoError(t, err)
	_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: []*telescopev1.Subject{user(bob.Username)}, Uids: []string{strings.ToUpper(added.GetGroupMembers()[0].GetUid())}})
	require.NoError(t, err)
	assert.Empty(t, listMembers(t, c, admin, g.GetSlug()).GetGroupMembers())
}

func TestGRPCAccess_AGrantAndASetOfTheSameCustomRoleAtOnceBothGo(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	slug := accessConnection(t, c, admin)
	role := testutil.UniqueSlug(t, "reader")
	_, err := c.roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
		Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: role, Name: "Reader", Permissions: []string{rbac.PermConnectionRead},
	}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: role})
	})

	var granted, set error
	var wg sync.WaitGroup
	err = s.WithTx(context.Background(), func(tx store.Store) error {
		if _, err := tx.LockRole(context.Background(), string(store.RoleBindingObjectConnection), role); err != nil {
			return err
		}
		wg.Go(func() {
			_, granted = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: connectionResource(slug), Subject: user(bob.Username), Role: role})
		})
		time.Sleep(300 * time.Millisecond)
		wg.Go(func() {
			_, set = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: connectionResource(slug), RoleBindings: []*telescopev1.RoleBindingEntry{
				{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
				{Subject: user(bob.Username), Role: role},
			}})
		})
		time.Sleep(300 * time.Millisecond)
		return nil
	})
	require.NoError(t, err)
	wg.Wait()

	assert.NoError(t, granted)
	assert.NoError(t, set)
	assert.Contains(t, bindingKeys(listBindings(t, c, admin, connectionResource(slug)).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+role)
}

func TestGRPCGroups_TheMembersOfAManagedGroupChangeOnlyWhenAsked(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	alice := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	manager := "terraform"
	g, err := c.groups.CreateGroup(admin, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: testutil.UniqueSlug(t, "grp"), Name: "Managed", Manager: &manager}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = c.groups.DeleteGroup(admin, &telescopev1.DeleteGroupRequest{Slug: g.GetSlug(), IgnoreManager: true})
	})
	members := []*telescopev1.Subject{user(alice.Username)}

	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: members})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_MANAGED_ELSEWHERE)
	_, err = c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: members, ValidateOnly: true})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_MANAGED_ELSEWHERE)
	assert.Empty(t, listMembers(t, c, admin, g.GetSlug()).GetGroupMembers())

	_, err = c.groups.AddGroupMembers(admin, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: members, IgnoreManager: true})
	require.NoError(t, err)
	_, err = c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: append(members, user(bob.Username)), IgnoreManager: true})
	require.NoError(t, err)

	_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: members})
	requireStatus(t, err, codes.FailedPrecondition, telescopev1.ErrorReason_MANAGED_ELSEWHERE)
	assert.ElementsMatch(t, []string{alice.Username, bob.Username}, memberNames(listMembers(t, c, admin, g.GetSlug()).GetGroupMembers()))

	_, err = c.groups.RemoveGroupMembers(admin, &telescopev1.RemoveGroupMembersRequest{Group: g.GetSlug(), Members: members, IgnoreManager: true})
	require.NoError(t, err)
	assert.Equal(t, []string{bob.Username}, memberNames(listMembers(t, c, admin, g.GetSlug()).GetGroupMembers()))
}

func TestGRPCAccess_TwoSetsOfTheSameCustomRolesInOtherOrdersBothGo(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	roles := make([]string, 2)
	for i := range roles {
		roles[i] = testutil.UniqueSlug(t, "reader")
		_, err := c.roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
			Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: roles[i], Name: roles[i], Permissions: []string{rbac.PermConnectionRead},
		}})
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = c.roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: roles[i]})
		})
	}
	set := func(slug string, first, second string) error {
		_, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: connectionResource(slug), RoleBindings: []*telescopev1.RoleBindingEntry{
			{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner},
			{Subject: user(bob.Username), Role: first},
			{Subject: user(bob.Username), Role: second},
		}})
		return err
	}
	a, b := accessConnection(t, c, admin), accessConnection(t, c, admin)

	errs := make([]error, 2)
	var wg sync.WaitGroup
	err := s.WithTx(context.Background(), func(tx store.Store) error {
		for _, role := range roles {
			if _, err := tx.LockRole(context.Background(), string(store.RoleBindingObjectConnection), role); err != nil {
				return err
			}
		}
		wg.Go(func() { errs[0] = set(a, roles[0], roles[1]) })
		wg.Go(func() { errs[1] = set(b, roles[1], roles[0]) })
		time.Sleep(500 * time.Millisecond)
		return nil
	})
	require.NoError(t, err)
	wg.Wait()

	assert.NoError(t, errs[0])
	assert.NoError(t, errs[1])
}
