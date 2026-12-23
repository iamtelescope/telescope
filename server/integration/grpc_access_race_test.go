package integration

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

const callWaits = 400 * time.Millisecond

func duringCall(t *testing.T, s store.Store, lock, change func(tx store.Store) error, call func() error) error {
	t.Helper()
	done := make(chan error, 1)
	require.NoError(t, s.WithTx(context.Background(), func(tx store.Store) error {
		if err := lock(tx); err != nil {
			return err
		}
		go func() { done <- call() }()
		time.Sleep(callWaits)
		return change(tx)
	}))
	return <-done
}

func TestGRPCAccess_ACallerWhoLosesTheRoleDuringTheCallChangesNothing(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	type call func(ctx context.Context, res *telescopev1.Resource, self string) error
	calls := map[string]call{
		"grant": func(ctx context.Context, res *telescopev1.Resource, _ string) error {
			_, err := c.access.GrantRole(ctx, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: rbac.RoleConnectionOwner})
			return err
		},
		"revoke": func(ctx context.Context, res *telescopev1.Resource, _ string) error {
			_, err := c.access.RevokeRole(ctx, &telescopev1.RevokeRoleRequest{Resource: res, Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner})
			return err
		},
		"set": func(ctx context.Context, res *telescopev1.Resource, self string) error {
			_, err := c.access.SetRoleBindings(ctx, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: []*telescopev1.RoleBindingEntry{
				{Subject: user(self), Role: rbac.RoleConnectionOwner},
			}})
			return err
		},
	}
	for name, run := range calls {
		t.Run(name, func(t *testing.T) {
			carol := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
			asCarol := testutil.WithBearer(context.Background(), issueToken(t, s, carol.ID, store.APITokenModeFull, nil))
			slug := accessConnection(t, c, admin)
			res := connectionResource(slug)
			conn, err := s.GetConnectionBySlug(context.Background(), slug)
			require.NoError(t, err)
			_, err = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(carol.Username), Role: rbac.RoleConnectionOwner})
			require.NoError(t, err)

			err = duringCall(t, s,
				func(tx store.Store) error {
					return tx.LockRoleBindings(context.Background(), store.RoleBindingObjectConnection, conn.ID)
				},
				func(tx store.Store) error {
					_, err := tx.RevokeRoleBinding(context.Background(), store.RoleBindingObjectConnection,
						store.RoleBindingKey{ObjectID: conn.ID, UserID: &carol.ID, Role: rbac.RoleConnectionOwner})
					return err
				},
				func() error { return run(asCarol, res, carol.Username) })

			assert.Equal(t, codes.NotFound, status.Code(err), err)
			assert.Equal(t, []string{"SUBJECT_KIND_USER/" + adminUser.Username + ":" + rbac.RoleConnectionOwner},
				bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()))
		})
	}
}

func TestGRPCAccess_AnAdminRevokedDuringTheCallCannotTakeTheRoleBack(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	mallory := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	asMallory := testutil.WithBearer(context.Background(), issueToken(t, s, mallory.ID, store.APITokenModeFull, nil))
	_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: user(mallory.Username), Role: rbac.RoleGlobalAdmin})
	require.NoError(t, err)
	var keep []*telescopev1.RoleBindingEntry
	for _, b := range listBindings(t, c, admin, globalResource()).GetRoleBindings() {
		keep = append(keep, &telescopev1.RoleBindingEntry{Subject: b.GetSubject(), Role: b.GetRole()})
	}

	err = duringCall(t, s,
		func(tx store.Store) error {
			return tx.LockRoleBindings(context.Background(), store.RoleBindingObjectGlobal, 0)
		},
		func(tx store.Store) error {
			_, err := tx.RevokeRoleBinding(context.Background(), store.RoleBindingObjectGlobal,
				store.RoleBindingKey{UserID: &mallory.ID, Role: rbac.RoleGlobalAdmin})
			return err
		},
		func() error {
			_, err := c.access.SetRoleBindings(asMallory, &telescopev1.SetRoleBindingsRequest{Resource: globalResource(), RoleBindings: keep, ValidateOnly: true})
			return err
		})

	assert.Equal(t, codes.PermissionDenied, status.Code(err), err)
}

func TestGRPCAccess_ARoleMadeStrongerDuringTheCallIsCheckedAsItIsNow(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	carol := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	asCarol := testutil.WithBearer(context.Background(), issueToken(t, s, carol.ID, store.APITokenModeFull, nil))
	newRole := func(perms ...string) string {
		slug := testutil.UniqueSlug(t, "role")
		_, err := c.roles.CreateRole(admin, &telescopev1.CreateRoleRequest{Role: &telescopev1.Role{
			Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: slug, Name: slug, Permissions: perms,
		}})
		require.NoError(t, err)
		t.Cleanup(func() {
			_, _ = c.roles.DeleteRole(admin, &telescopev1.DeleteRoleRequest{Kind: telescopev1.ResourceKind_RESOURCE_KIND_CONNECTION, Slug: slug})
		})
		return slug
	}
	granter := newRole(rbac.PermConnectionRead, rbac.PermConnectionGrant)

	for _, set := range []bool{false, true} {
		t.Run(fmt.Sprintf("set=%t", set), func(t *testing.T) {
			slug, role := accessConnection(t, c, admin), newRole(rbac.PermConnectionRead)
			res := connectionResource(slug)
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(carol.Username), Role: granter})
			require.NoError(t, err)
			entries := []*telescopev1.RoleBindingEntry{{Subject: user(bob.Username), Role: role}}
			for _, b := range listBindings(t, c, admin, res).GetRoleBindings() {
				entries = append(entries, &telescopev1.RoleBindingEntry{Subject: b.GetSubject(), Role: b.GetRole()})
			}

			var stored store.Role
			err = duringCall(t, s,
				func(tx store.Store) (err error) {
					stored, err = tx.LockRole(context.Background(), rbac.RoleKindConnection, role)
					return err
				},
				func(tx store.Store) error {
					_, err := tx.UpdateRole(context.Background(), store.UpdateRoleParams{ID: stored.ID, Name: stored.Name,
						Permissions: []string{rbac.PermConnectionRead, rbac.PermConnectionDelete}})
					return err
				},
				func() error {
					if set {
						_, err := c.access.SetRoleBindings(asCarol, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: entries})
						return err
					}
					_, err := c.access.GrantRole(asCarol, &telescopev1.GrantRoleRequest{Resource: res, Subject: user(bob.Username), Role: role})
					return err
				})

			assert.Equal(t, codes.PermissionDenied, status.Code(err), err)
			assert.NotContains(t, bindingKeys(listBindings(t, c, admin, res).GetRoleBindings()), "SUBJECT_KIND_USER/"+bob.Username+":"+role)
		})
	}
}

func TestGRPCGroups_ACallerWhoLosesTheRoleDuringTheCallChangesNoMembers(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	members := []*telescopev1.Subject{user(bob.Username)}

	for _, set := range []bool{false, true} {
		t.Run(fmt.Sprintf("set=%t", set), func(t *testing.T) {
			mallory := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
			asMallory := testutil.WithBearer(context.Background(), issueToken(t, s, mallory.ID, store.APITokenModeFull, nil))
			_, err := c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: globalResource(), Subject: user(mallory.Username), Role: rbac.RoleGlobalAdmin})
			require.NoError(t, err)
			g := grpcGroup(t, c, admin, "Team")
			stored, err := s.GetGroupBySlug(context.Background(), g.GetSlug())
			require.NoError(t, err)

			err = duringCall(t, s,
				func(tx store.Store) error { return tx.LockGroup(context.Background(), stored.ID) },
				func(tx store.Store) error {
					_, err := tx.RevokeRoleBinding(context.Background(), store.RoleBindingObjectGlobal,
						store.RoleBindingKey{UserID: &mallory.ID, Role: rbac.RoleGlobalAdmin})
					return err
				},
				func() error {
					if set {
						_, err := c.groups.SetGroupMembers(asMallory, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: members})
						return err
					}
					_, err := c.groups.AddGroupMembers(asMallory, &telescopev1.AddGroupMembersRequest{Group: g.GetSlug(), Members: members})
					return err
				})

			assert.Equal(t, codes.PermissionDenied, status.Code(err), err)
			assert.Empty(t, listMembers(t, c, admin, g.GetSlug()).GetGroupMembers())
		})
	}
}

func TestGRPCAccess_AGroupChangesItsMembersAndTakesAServiceAccountRoleAtOnce(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	g := grpcGroup(t, c, admin, "Owners")
	sa, err := s.CreateServiceAccount(context.Background(), store.CreateServiceAccountParams{
		Username: testutil.UniqueSlug(t, "sa"), CreatedBy: adminUser.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), sa.ID) })
	res := &telescopev1.Resource{Kind: telescopev1.ResourceKind_RESOURCE_KIND_SERVICE_ACCOUNT, Name: sa.Username}
	role := rbac.RoleServiceAccountOwner

	for i := range 25 {
		var members []*telescopev1.Subject
		if i%2 == 0 {
			members = []*telescopev1.Subject{user(bob.Username)}
		}
		var set, grant error
		var wg sync.WaitGroup
		wg.Go(func() {
			_, set = c.groups.SetGroupMembers(admin, &telescopev1.SetGroupMembersRequest{Group: g.GetSlug(), Members: members})
		})
		wg.Go(func() {
			_, grant = c.access.GrantRole(admin, &telescopev1.GrantRoleRequest{Resource: res, Subject: group(g.GetSlug()), Role: role})
		})
		wg.Wait()
		require.NoError(t, set)
		require.NoError(t, grant)
		_, err := c.access.RevokeRole(admin, &telescopev1.RevokeRoleRequest{Resource: res, Subject: group(g.GetSlug()), Role: role})
		require.NoError(t, err)
	}
}

func TestGRPCAccess_TheLongestListGoesWellWithinTheTimeOfATransaction(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	adminUser, admin := grpcAdmin(t, s)
	pool := s.(*postgres.Store).Pool()
	prefix := testutil.UniqueSlug(t, "bulk")
	const groups = rolebinding.MaxSetEntries - 1
	_, err := pool.Exec(context.Background(), `INSERT INTO groups (slug, name) SELECT $1 || '-' || n, $1 || '-' || n FROM generate_series(1, $2::int) n`, prefix, groups)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM groups WHERE slug LIKE $1 || '-%'`, prefix)
	})
	res := connectionResource(accessConnection(t, c, admin))
	owner := &telescopev1.RoleBindingEntry{Subject: user(adminUser.Username), Role: rbac.RoleConnectionOwner}
	want := []*telescopev1.RoleBindingEntry{owner}
	for i := range groups {
		want = append(want, &telescopev1.RoleBindingEntry{Subject: group(fmt.Sprintf("%s-%d", prefix, i+1)), Role: rbac.RoleConnectionViewer})
	}

	start := time.Now()
	out, err := c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: want})
	require.NoError(t, err)
	granted := time.Since(start)
	assert.Len(t, out.GetGranted(), groups)

	start = time.Now()
	out, err = c.access.SetRoleBindings(admin, &telescopev1.SetRoleBindingsRequest{Resource: res, RoleBindings: []*telescopev1.RoleBindingEntry{owner}, Revision: out.GetRevision()})
	require.NoError(t, err)
	revoked := time.Since(start)
	assert.Len(t, out.GetRevoked(), groups)
	assert.Len(t, out.GetRoleBindings(), 1)

	t.Logf("granted in %s, revoked in %s", granted, revoked)
	assert.Less(t, granted, 15*time.Second)
	assert.Less(t, revoked, 15*time.Second)
}
