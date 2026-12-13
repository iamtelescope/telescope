package rbac

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeObjectStore struct {
	fakeGlobalStore
	sources  []store.SourceRoleBinding
	accounts []store.ServiceAccountRoleBinding
}

func (f *fakeObjectStore) ListSourceRoleBindingsBySource(_ context.Context, id int64) ([]store.SourceRoleBinding, error) {
	out := []store.SourceRoleBinding{}
	for _, b := range f.sources {
		if b.SourceID == id {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeObjectStore) ListSourceRoleBindingsBySources(_ context.Context, ids []int64) ([]store.SourceRoleBinding, error) {
	out := []store.SourceRoleBinding{}
	for _, id := range ids {
		found, _ := f.ListSourceRoleBindingsBySource(context.Background(), id)
		out = append(out, found...)
	}
	return out, nil
}

func (f *fakeObjectStore) ListServiceAccountRoleBindingsByAccount(_ context.Context, id int64) ([]store.ServiceAccountRoleBinding, error) {
	out := []store.ServiceAccountRoleBinding{}
	for _, b := range f.accounts {
		if b.ServiceAccountID == id {
			out = append(out, b)
		}
	}
	return out, nil
}

func (f *fakeObjectStore) ListServiceAccountRoleBindingsByAccounts(_ context.Context, ids []int64) ([]store.ServiceAccountRoleBinding, error) {
	out := []store.ServiceAccountRoleBinding{}
	for _, id := range ids {
		found, _ := f.ListServiceAccountRoleBindingsByAccount(context.Background(), id)
		out = append(out, found...)
	}
	return out, nil
}

const alice = int64(7)

func aliceStore() *fakeObjectStore {
	return &fakeObjectStore{sources: []store.SourceRoleBinding{
		{UserID: ptr(alice), SourceID: 1, Role: RoleSourceUser},
		{UserID: ptr(alice), SourceID: 2, Role: RoleSourceViewer},
		{UserID: ptr(alice), SourceID: 3, Role: RoleSourceOwner},
	}}
}

func scoped(scope common.TokenScope) model.Principal {
	if scope.Sources.ByID == nil {
		scope.Sources.ByID = map[int64][]string{}
	}
	if scope.Connections.ByID == nil {
		scope.Connections.ByID = map[int64][]string{}
	}
	if scope.ServiceAccounts.ByID == nil {
		scope.ServiceAccounts.ByID = map[int64][]string{}
	}
	return model.Principal{ID: alice, TokenScope: &scope}
}

func TestScope_SourcePermissionsAreTheIntersection(t *testing.T) {
	s := aliceStore()
	caller := scoped(common.TokenScope{Sources: common.ObjectScope{ByID: map[int64][]string{
		1: {PermSourceRead, PermSourceUse},
		2: {PermSourceRead, PermSourceUse},
	}}})

	perms, err := SourcePermissionsFor(context.Background(), s, caller, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{PermSourceRead, PermSourceUse}, perms)

	perms, err = SourcePermissionsFor(context.Background(), s, caller, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{PermSourceRead}, perms, "the token cannot add use where its owner only reads")

	perms, err = SourcePermissionsFor(context.Background(), s, caller, 3)
	require.NoError(t, err)
	assert.Empty(t, perms, "a source the scope does not name does not exist for the token")
}

func TestScope_AllSourcesAppliesToEveryReadableSource(t *testing.T) {
	s := aliceStore()
	caller := scoped(common.TokenScope{Sources: common.ObjectScope{All: []string{PermSourceRead}}})

	for _, id := range []int64{1, 2, 3} {
		perms, err := SourcePermissionsFor(context.Background(), s, caller, id)
		require.NoError(t, err)
		assert.Equal(t, []string{PermSourceRead}, perms, "source %d", id)
	}

	v, err := SourceVisibility(context.Background(), s, caller, PermSourceRead)
	require.NoError(t, err)
	assert.False(t, v.Restrict, "a scope covering every source leaves visibility to the owner's bindings")

	v, err = SourceVisibility(context.Background(), s, caller, PermSourceUse)
	require.NoError(t, err)
	assert.True(t, v.Restrict)
	assert.Empty(t, v.IDs, "nothing in the scope grants use")
}

func TestScope_VisibilityIsRestrictedToNamedSources(t *testing.T) {
	s := aliceStore()
	caller := scoped(common.TokenScope{Sources: common.ObjectScope{ByID: map[int64][]string{
		1: {PermSourceRead, PermSourceUse},
		2: {PermSourceRead},
	}}})

	v, err := SourceVisibility(context.Background(), s, caller, PermSourceRead)
	require.NoError(t, err)
	assert.True(t, v.Restrict)
	assert.Equal(t, []int64{1, 2}, v.IDs)
	assert.False(t, v.All)

	v, err = SourceVisibility(context.Background(), s, caller, PermSourceUse)
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, v.IDs)
}

func TestScope_AdminTokenKeepsGlobalAccessOnlyWhereScoped(t *testing.T) {
	s := aliceStore()
	s.bindings = []store.GlobalRoleBinding{{UserID: ptr(alice), Role: RoleGlobalAdmin}}
	caller := scoped(common.TokenScope{Sources: common.ObjectScope{ByID: map[int64][]string{42: {PermSourceRead}}}})

	perms, err := SourcePermissionsFor(context.Background(), s, caller, 42)
	require.NoError(t, err)
	assert.Equal(t, []string{PermSourceRead}, perms, "an admin's global read still reaches the scoped source")

	v, err := SourceVisibility(context.Background(), s, caller, PermSourceRead)
	require.NoError(t, err)
	assert.Equal(t, store.Visibility{All: true, Restrict: true, IDs: []int64{42}}, v)

	global, err := GlobalPermissionsFor(context.Background(), s, caller)
	require.NoError(t, err)
	assert.Empty(t, global, "no global permission was scoped in")
}

func TestScope_GlobalPermissionsAreTheIntersection(t *testing.T) {
	s := aliceStore()
	s.bindings = []store.GlobalRoleBinding{{UserID: ptr(alice), Role: RoleGlobalSourceManager}}
	caller := scoped(common.TokenScope{Global: []string{PermGlobalCreateSource, PermGlobalCreateConnection}})

	perms, err := GlobalPermissionsFor(context.Background(), s, caller)
	require.NoError(t, err)
	assert.Equal(t, []string{PermGlobalCreateSource}, perms)
}

func TestScope_BulkPermissionsAreScopedPerSource(t *testing.T) {
	s := aliceStore()
	caller := scoped(common.TokenScope{Sources: common.ObjectScope{ByID: map[int64][]string{1: {PermSourceUse}}}})

	byID, err := ComputeSourcePermissionsBulk(context.Background(), s, caller, []int64{1, 2, 3})
	require.NoError(t, err)
	assert.Equal(t, []string{PermSourceUse}, byID[1])
	assert.Empty(t, byID[2])
	assert.Empty(t, byID[3])
}

func TestScope_UnscopedCallerIsUnchanged(t *testing.T) {
	s := aliceStore()
	perms, err := SourcePermissionsFor(context.Background(), s, model.Principal{ID: alice}, 2)
	require.NoError(t, err)
	assert.Equal(t, []string{PermSourceRead}, perms)

	v, err := SourceVisibility(context.Background(), s, model.Principal{ID: alice}, PermSourceRead)
	require.NoError(t, err)
	assert.False(t, v.Restrict)
}

func TestServiceAccounts_OwnerGetsRolePermissions(t *testing.T) {
	s := &fakeObjectStore{accounts: []store.ServiceAccountRoleBinding{
		{UserID: ptr(alice), ServiceAccountID: 50, Role: RoleServiceAccountOwner},
	}}
	perms, err := ServiceAccountPermissionsFor(context.Background(), s, model.Principal{ID: alice}, 50)
	require.NoError(t, err)
	assert.ElementsMatch(t, Roles[RoleKindServiceAccount][RoleServiceAccountOwner].Permissions, perms)

	perms, err = ServiceAccountPermissionsFor(context.Background(), s, model.Principal{ID: alice}, 51)
	require.NoError(t, err)
	assert.Empty(t, perms)
}

func TestServiceAccounts_AnAccountActsOnAccountsByItsRoles(t *testing.T) {
	s := &fakeObjectStore{accounts: []store.ServiceAccountRoleBinding{
		{GroupID: ptr(3), ServiceAccountID: 50, Role: RoleServiceAccountOwner},
	}}
	s.groups = []int64{3}
	caller := model.Principal{ID: alice, Kind: store.UserKindServiceAccount}

	perms, err := ServiceAccountPermissionsFor(context.Background(), s, caller, 50)
	require.NoError(t, err)
	assert.ElementsMatch(t, Roles[RoleKindServiceAccount][RoleServiceAccountOwner].Permissions, perms)

	perms, err = ServiceAccountPermissionsFor(context.Background(), s, caller, 51)
	require.NoError(t, err)
	assert.Empty(t, perms)

	s.bindings = []store.GlobalRoleBinding{{GroupID: ptr(3), Role: RoleGlobalServiceAccountManager}}
	global, err := GlobalPermissionsFor(context.Background(), s, caller)
	require.NoError(t, err)
	assert.Contains(t, global, PermGlobalCreateServiceAccount)
}

func TestScope_ServiceAccountPermissionsAreTheIntersection(t *testing.T) {
	s := &fakeObjectStore{accounts: []store.ServiceAccountRoleBinding{
		{UserID: ptr(alice), ServiceAccountID: 50, Role: RoleServiceAccountOwner},
		{UserID: ptr(alice), ServiceAccountID: 51, Role: RoleServiceAccountOwner},
	}}
	s.bindings = []store.GlobalRoleBinding{{UserID: ptr(alice), Role: RoleGlobalServiceAccountManager}}

	caller := scoped(common.TokenScope{ServiceAccounts: common.ObjectScope{ByID: map[int64][]string{
		50: {PermServiceAccountRead, PermServiceAccountManageTokens},
	}}})
	perms, err := ServiceAccountPermissionsFor(context.Background(), s, caller, 50)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{PermServiceAccountRead, PermServiceAccountManageTokens}, perms)

	perms, err = ServiceAccountPermissionsFor(context.Background(), s, caller, 51)
	require.NoError(t, err)
	assert.Empty(t, perms, "an account the scope does not name does not exist for the token")

	v, err := ServiceAccountVisibility(context.Background(), s, caller, PermServiceAccountRead)
	require.NoError(t, err)
	assert.True(t, v.Restrict)
	assert.Equal(t, []int64{50}, v.IDs)

	global, err := GlobalPermissionsFor(context.Background(), s, caller)
	require.NoError(t, err)
	assert.NotContains(t, global, PermGlobalCreateServiceAccount, "a scope without it drops it")

	caller = scoped(common.TokenScope{Global: []string{PermGlobalCreateServiceAccount}})
	global, err = GlobalPermissionsFor(context.Background(), s, caller)
	require.NoError(t, err)
	assert.Contains(t, global, PermGlobalCreateServiceAccount, "a scope naming it keeps it")
}

func TestCatalog_CoversEveryRolePermission(t *testing.T) {
	for kind, roles := range Roles {
		for name, role := range roles {
			for _, p := range role.Permissions {
				assert.True(t, slices.ContainsFunc(Catalog[kind], func(c Permission) bool { return c.Name == p }),
					"%s role %s grants %s, which the catalog does not describe", kind, name, p)
			}
		}
	}
}

func TestCatalog_TokenScopesCoverServiceAccounts(t *testing.T) {
	catalog := TokenScopeCatalog()
	assert.Equal(t, Catalog[RoleKindServiceAccount], catalog[RoleKindServiceAccount])
	assert.True(t, IsTokenScopePermission(RoleKindSource, PermSourceUse))
	assert.True(t, IsTokenScopePermission(RoleKindServiceAccount, PermServiceAccountManageTokens))
	assert.True(t, IsTokenScopePermission(RoleKindGlobal, PermGlobalManageTokensServiceAccount))
	assert.False(t, IsTokenScopePermission(RoleKindSource, "nope"))
	assert.False(t, IsTokenScopePermission(RoleKindSource, PermServiceAccountManageTokens))
}

func TestBuiltinRoles_AreAddressedBySlug(t *testing.T) {
	for kind, roles := range Roles {
		names := map[string]bool{}
		for slug, role := range roles {
			assert.Equal(t, slug, role.Slug, "%s role %s is keyed by its slug", kind, slug)
			assert.True(t, IsBuiltinRole(slug), "%s role %s carries the built-in prefix", kind, slug)
			assert.Regexp(t, `^[a-z0-9-]{1,63}$`, slug)
			assert.NotEmpty(t, role.Name, "%s role %s has a name", kind, slug)
			assert.NotEmpty(t, role.Description, "%s role %s has a description", kind, slug)
			assert.False(t, names[role.Name], "%s role name %q is unique within its kind", kind, role.Name)
			names[role.Name] = true
			got, ok := BuiltinRole(kind, slug)
			assert.True(t, ok)
			assert.Equal(t, role, got)
		}
	}
	_, ok := BuiltinRole(RoleKindSource, "owner")
	assert.False(t, ok, "the name before the prefix is not a role")
	_, ok = BuiltinRole(RoleKindSource, RoleGlobalAdmin)
	assert.False(t, ok, "a slug is looked up within its kind")
}

func TestCatalog_EveryPermissionSaysWhatItAllows(t *testing.T) {
	for kind, perms := range Catalog {
		for _, p := range perms {
			assert.NotEmpty(t, p.Description, "%s %s has a description", kind, p.Name)
			assert.NotEmpty(t, p.Operations, "%s %s lists the operations it allows", kind, p.Name)
		}
	}
}
