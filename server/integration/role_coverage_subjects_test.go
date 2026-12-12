package integration

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const hiddenAccess = "access on objects where you cannot grant roles"

var helpdesk = []string{
	rbac.PermGlobalReadUser, rbac.PermGlobalEditUser, rbac.PermGlobalResetUser,
	rbac.PermGlobalReadGroup, rbac.PermGlobalManageMembersGroup, rbac.PermGlobalDeleteGroup,
}

func requireExceeds(t *testing.T, err error) string {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.PermissionDenied, st.Code(), st.Message())
	reason := ""
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			reason = info.GetReason()
		}
	}
	assert.Equal(t, telescopev1.ErrorReason_EXCEEDS_CALLER_ACCESS.String(), reason)
	return st.Message()
}

func TestRoleCoverage_GroupsAndUsersNeedTheirWholeAccess(t *testing.T) {
	c := newCoverageE2E(t)
	ctx := context.Background()
	people := telescopev1.NewUserServiceClient(c.conn)
	groups := telescopev1.NewGroupServiceClient(c.conn)

	_, conn := c.connection(t)
	t.Cleanup(func() { _, _ = c.conns.DeleteConnection(c.ctx, &telescopev1.DeleteConnectionRequest{Slug: conn}) })
	_, hidden := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, hidden)
	shownID, shown := c.source(t, conn)
	dropSource(t, grpcClients{sources: c.sources}, c.ctx, shown)

	desk := c.as(t, c.admin, globalScope(helpdesk...), sourceScope(shownID, rbac.PermSourceRead, rbac.PermSourceGrant, rbac.PermSourceUse))
	newGroup := func(t *testing.T) string {
		slug := testutil.UniqueSlug(t, "cov")
		_, err := groups.CreateGroup(c.ctx, &telescopev1.CreateGroupRequest{Group: &telescopev1.Group{Slug: slug, Name: slug}})
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = groups.DeleteGroup(c.ctx, &telescopev1.DeleteGroupRequest{Slug: slug}) })
		return slug
	}
	person := func(t *testing.T) store.User {
		return testutil.CreateLocalUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
	}

	t.Run("a user without roles can be deactivated and activated", func(t *testing.T) {
		plain := person(t)
		_, err := people.SetUserActive(desk, &telescopev1.SetUserActiveRequest{Username: plain.Username, Active: false})
		require.NoError(t, err)
		_, err = people.SetUserActive(desk, &telescopev1.SetUserActiveRequest{Username: plain.Username, Active: true})
		require.NoError(t, err)
	})

	t.Run("the helpdesk cannot reset an admin's sign-in", func(t *testing.T) {
		other := testutil.CreateAdminUser(t, c.s, testutil.UniqueUsername(t), "p@ssword12")
		msg := requireExceeds(t, func() error {
			_, err := people.RegenerateInvite(desk, &telescopev1.RegenerateInviteRequest{Username: other.Username})
			return err
		}())
		assert.Contains(t, msg, hiddenAccess, "without grant_global_role the global role is not named")
		assert.NotContains(t, msg, rbac.RoleGlobalAdmin)
		_, err := people.SetUserActive(desk, &telescopev1.SetUserActiveRequest{Username: other.Username, Active: false})
		requireExceeds(t, err)
		u, err := c.s.GetUserByID(ctx, other.ID)
		require.NoError(t, err)
		assert.True(t, u.IsActive, "the refused deactivation changed nothing")
	})

	t.Run("the helpdesk cannot add itself to the admins", func(t *testing.T) {
		seed := person(t)
		dropAdminsGroupAfter(t, c.s)
		require.NoError(t, users.GrantAdminBySystem(ctx, c.s, testutil.AuditRecorder(), seed, "test"))
		_, err := groups.AddGroupMembers(desk, &telescopev1.AddGroupMembersRequest{
			Group: rbac.AdminGroupSlug, Members: []*telescopev1.Subject{user(c.admin.Username)},
		})
		requireExceeds(t, err)
		members, err := c.s.ListGroupsOf(ctx, c.admin.ID)
		require.NoError(t, err)
		assert.False(t, slices.ContainsFunc(members, func(g store.Group) bool { return g.Slug == rbac.AdminGroupSlug }))
	})

	t.Run("the refusal names only what the caller may grant on", func(t *testing.T) {
		bob := person(t)
		require.NoError(t, c.grant(c.ctx, sourceResource(hidden), user(bob.Username), rbac.RoleSourceViewer))
		require.NoError(t, c.grant(c.ctx, sourceResource(shown), user(bob.Username), rbac.RoleSourceRawQueryUser))
		_, err := people.SetUserActive(desk, &telescopev1.SetUserActiveRequest{Username: bob.Username, Active: false})
		msg := requireExceeds(t, err)
		assert.Contains(t, msg, "role "+rbac.RoleSourceRawQueryUser+" on source "+shown+" needs "+rbac.PermSourceRawQuery)
		assert.Contains(t, msg, hiddenAccess)
		assert.NotContains(t, msg, hidden, "a source the caller cannot grant on is not named")

		rows := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetUser, ID: bob.ID}})
		i := slices.IndexFunc(rows, func(r store.AuditEvent) bool {
			return r.Action == string(audit.UserDeactivate) && r.Outcome == audit.OutcomeDenied
		})
		require.NotEqual(t, -1, i)
		require.NotNil(t, rows[i].Reason)
		assert.Equal(t, rbac.ReasonNotCovered, *rows[i].Reason)
		assert.Contains(t, string(rows[i].Details), hidden, "the audit log keeps the full reason")
		assert.Contains(t, string(rows[i].Details), shown)
	})

	t.Run("a group's roles guard its members and its deletion", func(t *testing.T) {
		team := newGroup(t)
		member := person(t)
		require.NoError(t, c.grant(c.ctx, sourceResource(hidden), group(team), rbac.RoleSourceViewer))
		_, err := groups.AddGroupMembers(c.ctx, &telescopev1.AddGroupMembersRequest{Group: team, Members: []*telescopev1.Subject{user(member.Username)}})
		require.NoError(t, err)

		_, err = groups.AddGroupMembers(desk, &telescopev1.AddGroupMembersRequest{Group: team, Members: []*telescopev1.Subject{user(person(t).Username)}})
		requireExceeds(t, err)
		_, err = groups.RemoveGroupMembers(desk, &telescopev1.RemoveGroupMembersRequest{Group: team, Members: []*telescopev1.Subject{user(member.Username)}})
		requireExceeds(t, err)
		_, err = groups.DeleteGroup(desk, &telescopev1.DeleteGroupRequest{Slug: team})
		requireExceeds(t, err)

		empty := newGroup(t)
		_, err = groups.AddGroupMembers(desk, &telescopev1.AddGroupMembersRequest{Group: empty, Members: []*telescopev1.Subject{user(member.Username)}})
		require.NoError(t, err, "a group without roles gives nothing")
		_, err = groups.DeleteGroup(desk, &telescopev1.DeleteGroupRequest{Slug: empty})
		require.NoError(t, err)
	})

	t.Run("an unknown role stops everyone and the CLI still deactivates", func(t *testing.T) {
		stuck := person(t)
		src, err := c.s.GetSourceBySlug(ctx, shown)
		require.NoError(t, err)
		testutil.GrantSourceRoleToUserFixture(t, c.s, src.ID, stuck.ID, "tlsc-ghost")
		_, err = people.SetUserActive(c.ctx, &telescopev1.SetUserActiveRequest{Username: stuck.Username, Active: false})
		msg := requireExceeds(t, err)
		assert.Contains(t, msg, "tlsc-ghost", "the admin may grant on the source, so the role is named")

		changed, err := users.DeactivateBySystem(ctx, c.s, testutil.AuditRecorder(), stuck, "telescope user deactivate")
		require.NoError(t, err)
		assert.True(t, changed)
		u, err := c.s.GetUserByID(ctx, stuck.ID)
		require.NoError(t, err)
		assert.False(t, u.IsActive)
		rows := c.list(t, store.AuditListParams{Target: &store.AuditTarget{Kind: audit.TargetUser, ID: stuck.ID}})
		i := slices.IndexFunc(rows, func(r store.AuditEvent) bool {
			return r.Action == string(audit.UserDeactivate) && r.Outcome == audit.OutcomeOK
		})
		require.NotEqual(t, -1, i)
		assert.Equal(t, audit.ViaSystem, rows[i].Via)
		assert.Equal(t, audit.ActorSystem, rows[i].ActorKind)

		changed, err = users.DeactivateBySystem(ctx, c.s, testutil.AuditRecorder(), stuck, "telescope user deactivate")
		require.NoError(t, err)
		assert.False(t, changed, "deactivating twice records nothing")
	})
}
