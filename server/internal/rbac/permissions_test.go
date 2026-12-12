package rbac

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeGlobalStore struct {
	bindings   []store.GlobalRoleBinding
	groups     []int64
	bindingErr error
	groupErr   error
}

func (f *fakeGlobalStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, groupIDs []int64) ([]store.GlobalRoleBinding, error) {
	if f.bindingErr != nil {
		return nil, f.bindingErr
	}
	var out []store.GlobalRoleBinding
	for _, b := range f.bindings {
		if (b.UserID != nil && *b.UserID == userID) ||
			(b.GroupID != nil && slices.Contains(groupIDs, *b.GroupID)) {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeGlobalStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}
func (f *fakeGlobalStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) {
	return f.groups, f.groupErr
}

func ptr(i int64) *int64 { return &i }

func TestGlobalPermissionsFor_AdminRoleViaGroup_GetsFullSet(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{{ID: 1, GroupID: ptr(42), Role: RoleGlobalAdmin}},
		groups:   []int64{42},
	}
	got, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.NoError(t, err)

	for _, perm := range []string{
		PermGlobalReadUser,
		PermGrantGlobalRole,
		PermGlobalCreateSource,
		PermGlobalCreateConnection,
	} {
		assert.Contains(t, got, perm, "admin must have %s (SPA menu gate)", perm)
	}
	assert.Len(t, got, len(Roles[RoleKindGlobal][RoleGlobalAdmin].Permissions)+len(OwnPermissionsOf(store.UserKindUser)))
}

func withOwn(perms ...string) []string {
	out := append(OwnPermissionsOf(store.UserKindUser), perms...)
	slices.Sort(out)
	return out
}

func TestGlobalPermissionsFor_NoBindings_OnlyOwn(t *testing.T) {
	got, err := GlobalPermissionsFor(context.Background(),
		&fakeGlobalStore{}, model.Principal{ID: 7})
	require.NoError(t, err)
	assert.Equal(t, withOwn(), got, "a person always holds the own permissions")
}

func TestGlobalPermissionsFor_OwnPermissions(t *testing.T) {
	sa, err := GlobalPermissionsFor(context.Background(), &fakeGlobalStore{}, model.Principal{ID: 7, Kind: store.UserKindServiceAccount})
	require.NoError(t, err)
	assert.Equal(t, []string{PermManageOwnSavedViews, PermViewOwnHistory}, sa, "a service account never manages its tokens on its own")

	scoped, err := GlobalPermissionsFor(context.Background(), &fakeGlobalStore{},
		model.Principal{ID: 7, TokenScope: &common.TokenScope{Global: []string{PermViewOwnHistory}}})
	require.NoError(t, err)
	assert.Equal(t, []string{PermViewOwnHistory}, scoped, "a scoped token holds only what it was given")

	none, err := GlobalPermissionsFor(context.Background(), &fakeGlobalStore{}, model.Principal{ID: 7, TokenScope: &common.TokenScope{}})
	require.NoError(t, err)
	assert.NotNil(t, none, "must be [] not null for the SPA's iteration")
	assert.Empty(t, none)

	for _, p := range OwnPermissions {
		assert.True(t, IsTokenScopePermission(RoleKindGlobal, p.Name), "%s can be given to a token", p.Name)
		assert.NotContains(t, Catalog[RoleKindGlobal], p, "%s is not a role permission", p.Name)
	}
}

func TestGlobalPermissionsFor_NonAdmin_DirectUserBinding(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{
			{ID: 1, UserID: ptr(7), Role: "tlsc-source-manager"},
			{ID: 2, UserID: ptr(999), Role: "tlsc-admin"},
		},
	}
	got, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.NoError(t, err)
	assert.Equal(t, withOwn(PermGlobalCreateSource), got)
}

func TestGlobalPermissionsFor_NonAdmin_GroupBinding(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{
			{ID: 1, GroupID: ptr(42), Role: "tlsc-connection-manager"},
			{ID: 2, GroupID: ptr(43), Role: "tlsc-admin"},
		},
		groups: []int64{42},
	}
	got, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.NoError(t, err)
	assert.Equal(t, withOwn(PermGlobalCreateConnection), got)
}

func TestGlobalPermissionsFor_NonAdmin_UnionAndDedup(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{
			{ID: 1, UserID: ptr(7), Role: "tlsc-source-manager"},
			{ID: 2, GroupID: ptr(42), Role: "tlsc-connection-manager"},
			{ID: 3, GroupID: ptr(42), Role: "tlsc-source-manager"},
		},
		groups: []int64{42},
	}
	got, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.NoError(t, err)
	assert.Equal(t, withOwn(PermGlobalCreateConnection, PermGlobalCreateSource), got)
}

func TestGlobalPermissionsFor_NonAdmin_UnknownRoleSkipped(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{
			{ID: 1, UserID: ptr(7), Role: "ghost_role"},
		},
	}
	got, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.NoError(t, err)
	assert.Equal(t, withOwn(), got)
}

func TestGlobalPermissionsFor_StoreError(t *testing.T) {
	s := &fakeGlobalStore{bindingErr: errors.New("db down")}
	_, err := GlobalPermissionsFor(context.Background(), s, model.Principal{ID: 7})
	require.Error(t, err)
}

func TestRequireGlobalPermission(t *testing.T) {
	s := &fakeGlobalStore{
		bindings: []store.GlobalRoleBinding{{ID: 1, UserID: ptr(7), Role: "tlsc-source-manager"}},
	}
	require.NoError(t,
		RequireGlobalPermission(context.Background(), s, model.Principal{ID: 7}, PermGlobalCreateSource))

	err := RequireGlobalPermission(context.Background(), s, model.Principal{ID: 7}, PermGlobalCreateConnection)
	assert.ErrorIs(t, err, ErrForbidden)
}

func TestRequireGlobalPermission_StoreError(t *testing.T) {
	s := &fakeGlobalStore{bindingErr: errors.New("db down")}
	err := RequireGlobalPermission(context.Background(), s, model.Principal{ID: 7}, PermGlobalReadUser)
	require.Error(t, err)
	assert.NotErrorIs(t, err, ErrForbidden, "store errors must be distinguishable from denial")
}
