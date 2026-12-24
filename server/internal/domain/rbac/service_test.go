package rbac_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type fakeStore struct {
	audited         []string
	orphaned        []string
	listUsers       []store.User
	listWithGroups  []store.UserWithGroups
	byID            map[int64]store.UserWithGroups
	err             error
	notFoundOnGetID bool

	listGroups        []store.GroupSummary
	userParams        store.UserListParams
	groupParams       store.GroupListParams
	members           []store.GroupMember
	memberParams      store.GroupMemberListParams
	groupByID         map[int64]store.GroupWithDetails
	groupNotFound     bool
	groupCreateErr    error
	groupUpdateErr    error
	groupDeleteErr    error
	createdGroupID    int64
	createdGroupName  string
	createdGroupSlug  string
	takenSlugs        map[string]bool
	updatedGroupID    int64
	updatedGroupName  string
	deletedGroupID    int64
	addUsersGroupID   int64
	addUsersIDs       []int64
	addUsersErr       error
	roleBindingCounts []store.GlobalRoleBindingCount
	roleBindingErr    error
	removeUsersErr    error
	removedGroupID    int64
	removedUserIDs    []int64
	grantRoleErr      error
	grantedGroupID    int64
	grantedRole       string
	revokeRoleErr     error
	revokedGroupID    int64
	revokedRole       string
	grantedUserID     int64
	revokedUserID     int64
	noManageRBAC      bool
	nothingVisible    bool
}

var manager = model.Principal{ID: 1, Username: "manager"}

func (f *fakeStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, _ []int64) ([]store.GlobalRoleBinding, error) {
	if f.noManageRBAC {
		return nil, nil
	}
	uid := userID
	return []store.GlobalRoleBinding{{ID: 1, UserID: &uid, Role: "tlsc-admin"}}, nil
}

func (f *fakeStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (f *fakeStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) {
	return nil, nil
}

func (f *fakeStore) ListUsersPage(_ context.Context, in store.UserListParams) ([]store.User, int, error) {
	f.userParams = in
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.listUsers, len(f.listUsers), nil
}

func (f *fakeStore) ListUsersWithGroupsPage(_ context.Context, in store.UserListParams) ([]store.UserWithGroups, int, error) {
	f.userParams = in
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.listWithGroups, len(f.listWithGroups), nil
}

func (f *fakeStore) GetUserWithGroupsByID(_ context.Context, id int64) (store.UserWithGroups, error) {
	if f.err != nil {
		return store.UserWithGroups{}, f.err
	}
	if f.notFoundOnGetID {
		return store.UserWithGroups{}, store.ErrNotFound
	}
	u, ok := f.byID[id]
	if !ok {
		return store.UserWithGroups{}, store.ErrNotFound
	}
	return u, nil
}

var defaultUsernames = map[string]int64{"bob": 7}

func (f *fakeStore) GetUserByUsername(_ context.Context, username string) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	if f.notFoundOnGetID {
		return store.User{}, store.ErrNotFound
	}
	for _, u := range f.byID {
		if u.User.Username == username {
			return u.User, nil
		}
	}
	if id, ok := defaultUsernames[username]; ok {
		return store.User{ID: id, Username: username}, nil
	}
	return store.User{}, store.ErrNotFound
}

func (f *fakeStore) GetUserRefsByUsernames(ctx context.Context, usernames []string) (map[string]store.UserRef, error) {
	out := map[string]store.UserRef{}
	for _, name := range usernames {
		u, err := f.GetUserByUsername(ctx, name)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[name] = store.UserRef{ID: u.ID, Kind: store.UserKindUser}
	}
	return out, nil
}

func (f *fakeStore) GetServiceAccountByUsername(context.Context, string) (store.ServiceAccount, error) {
	return store.ServiceAccount{}, store.ErrNotFound
}

func (f *fakeStore) ListSubjectRoleBindingsPage(context.Context, store.SubjectRoleBindingListParams) ([]store.SubjectRoleBindingRow, int, error) {
	return nil, 0, nil
}

func (f *fakeStore) AnyVisible(context.Context, store.VisibleKind, store.Visibility) (bool, error) {
	return !f.nothingVisible, nil
}

func (f *fakeStore) ListGlobalRoleBindingsPage(context.Context, store.RoleBindingListParams) ([]store.RoleBindingRow, int, error) {
	return nil, 0, nil
}

func (f *fakeStore) GrantRoleBinding(ctx context.Context, _ store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error) {
	var err error
	if key.GroupID != nil {
		err = f.GrantGlobalRoleToGroup(ctx, *key.GroupID, key.Role)
	} else {
		err = f.GrantGlobalRoleToUser(ctx, *key.UserID, key.Role)
	}
	if err != nil {
		return store.RoleBindingRow{}, false, err
	}
	return store.RoleBindingRow{Role: key.Role}, true, nil
}

func (f *fakeStore) ListGroupsPage(_ context.Context, in store.GroupListParams) ([]store.GroupSummary, int, error) {
	f.groupParams = in
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.listGroups, len(f.listGroups), nil
}

func (f *fakeStore) GroupMembersRevision(context.Context, int64) (string, error) {
	return "", nil
}

func (f *fakeStore) ListAllGroupMembers(context.Context, int64) ([]store.GroupMember, error) {
	return nil, nil
}

func (f *fakeStore) RoleBindingRevision(context.Context, store.RoleBindingObject, int64) (string, error) {
	return "", nil
}

func (f *fakeStore) ListGroupMembersPage(_ context.Context, in store.GroupMemberListParams) ([]store.GroupMember, int, error) {
	f.memberParams = in
	if f.err != nil {
		return nil, 0, f.err
	}
	return f.members, len(f.members), nil
}

func (f *fakeStore) GetGroupWithDetailsByID(_ context.Context, id int64) (store.GroupWithDetails, error) {
	if f.err != nil {
		return store.GroupWithDetails{}, f.err
	}
	if f.groupNotFound {
		return store.GroupWithDetails{}, store.ErrNotFound
	}
	g, ok := f.groupByID[id]
	if !ok {
		return store.GroupWithDetails{}, store.ErrNotFound
	}
	return g, nil
}

func (f *fakeStore) GetGroupBySlug(_ context.Context, slug string) (store.Group, error) {
	if f.err != nil {
		return store.Group{}, f.err
	}
	if f.groupNotFound {
		return store.Group{}, store.ErrNotFound
	}
	for _, g := range f.groupByID {
		if g.Slug == slug {
			return g.Group, nil
		}
	}
	return store.Group{}, store.ErrNotFound
}

func (f *fakeStore) GroupSlugExists(_ context.Context, slug string) (bool, error) {
	if f.takenSlugs[slug] {
		return true, nil
	}
	for _, g := range f.groupByID {
		if g.Slug == slug {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeStore) CreateGroup(_ context.Context, slug, name string) (store.Group, error) {
	if f.groupCreateErr != nil {
		return store.Group{}, f.groupCreateErr
	}
	f.createdGroupSlug = slug
	f.createdGroupName = name
	f.createdGroupID = 7
	g := store.Group{ID: 7, Slug: slug, Name: name}
	if f.groupByID == nil {
		f.groupByID = map[int64]store.GroupWithDetails{}
	}
	f.groupByID[7] = store.GroupWithDetails{Group: g}
	return g, nil
}

func (f *fakeStore) UpdateGroupName(_ context.Context, id int64, name string) error {
	f.updatedGroupID = id
	f.updatedGroupName = name
	return f.groupUpdateErr
}

func (f *fakeStore) DeleteGroup(_ context.Context, id int64) error {
	f.deletedGroupID = id
	return f.groupDeleteErr
}

func (f *fakeStore) ListServiceAccountsOrphanedBy(context.Context, store.OwnerLoss) ([]string, error) {
	return f.orphaned, nil
}

func (f *fakeStore) AddUsersToGroup(_ context.Context, groupID int64, userIDs []int64) error {
	f.addUsersGroupID = groupID
	f.addUsersIDs = userIDs
	return f.addUsersErr
}

func (f *fakeStore) CountRoleBindingsOfKind(context.Context, string) (map[string]int, error) {
	return map[string]int{}, nil
}

func (f *fakeStore) CountGlobalRoleBindings(_ context.Context) ([]store.GlobalRoleBindingCount, error) {
	if f.roleBindingErr != nil {
		return nil, f.roleBindingErr
	}
	return f.roleBindingCounts, nil
}

func (f *fakeStore) RemoveUsersFromGroup(_ context.Context, groupID int64, userIDs []int64) error {
	f.removedGroupID = groupID
	f.removedUserIDs = userIDs
	return f.removeUsersErr
}

func (f *fakeStore) GrantGlobalRoleToGroup(_ context.Context, groupID int64, role string) error {
	f.grantedGroupID = groupID
	f.grantedRole = role
	return f.grantRoleErr
}

func (f *fakeStore) RevokeGlobalRoleFromGroup(_ context.Context, groupID int64, role string) error {
	f.revokedGroupID = groupID
	f.revokedRole = role
	return f.revokeRoleErr
}

func (f *fakeStore) GrantGlobalRoleToUser(_ context.Context, userID int64, role string) error {
	f.grantedUserID = userID
	f.grantedRole = role
	return f.grantRoleErr
}

func (f *fakeStore) RevokeGlobalRoleFromUser(_ context.Context, userID int64, role string) error {
	f.revokedUserID = userID
	f.revokedRole = role
	return f.revokeRoleErr
}

func TestService_GrantGlobalRoleToUser(t *testing.T) {
	fake := &fakeStore{}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	require.NoError(t, svc.GrantGlobalRoleToUser(context.Background(), manager, "bob", "tlsc-admin"))
	assert.Equal(t, int64(7), fake.grantedUserID)
	assert.Equal(t, "tlsc-admin", fake.grantedRole)
}

func TestService_GrantGlobalRoleToUser_UnknownRole(t *testing.T) {
	fake := &fakeStore{}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	err := svc.GrantGlobalRoleToUser(context.Background(), manager, "bob", "tlsc-owner")
	assert.ErrorIs(t, err, rbacdomain.ErrUnknownGlobalRole, "a source role name is not a global role")
	assert.Zero(t, fake.grantedUserID, "the store must not be touched for an unknown role")
}

func TestService_RevokeGlobalRoleFromUser(t *testing.T) {
	fake := &fakeStore{}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	require.NoError(t, svc.RevokeGlobalRoleFromUser(context.Background(), manager, "bob", "tlsc-source-manager"))
	assert.Equal(t, int64(7), fake.revokedUserID)
	assert.Equal(t, "tlsc-source-manager", fake.revokedRole)
}

func TestService_GetUser_RolesMarshalAsArray(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{byID: map[int64]store.UserWithGroups{
		7: {User: store.User{ID: 7, Username: "bob"}},
	}}, audit.NewRecorder(audit.Privacy{}, false, nil))

	u, err := svc.GetUser(context.Background(), manager, "bob")
	require.NoError(t, err)
	assert.NotNil(t, u.Roles)
	assert.Empty(t, u.Roles)
}

func TestService_ListSimpleUsers_MapsFirstAndLastName(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{
		listUsers: []store.User{
			{ID: 1, Username: "alice", FirstName: "Alice", LastName: "A"},
			{ID: 2, Username: "bob"},
		},
	}, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{}})
	require.NoError(t, err)
	got := res.Items
	require.Len(t, got, 2)

	assert.Equal(t, "alice", got[0].Username)
	assert.Equal(t, "Alice", got[0].FirstName)
	assert.Equal(t, "A", got[0].LastName)
	assert.Equal(t, "", got[1].FirstName, "unset FirstName stays empty")
	assert.Equal(t, "", got[1].LastName, "unset LastName stays empty")
}

func TestService_ListSimpleUsers_EmptyReturnsEmptySlice(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{listUsers: nil}, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{}})
	require.NoError(t, err)
	require.NotNil(t, res.Items, "empty list must be a non-nil slice so JSON marshals as []")
	assert.Empty(t, res.Items)
}

func TestService_ListUsers_PreservesGroupsAndIsActive(t *testing.T) {
	last := time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC)
	svc := rbacdomain.NewService(&fakeStore{
		listWithGroups: []store.UserWithGroups{
			{
				User:   store.User{ID: 1, Username: "alice", FirstName: "Alice A", IsActive: true, LastLoginAt: &last},
				Groups: []store.GroupRef{{ID: 10, Name: "dev", Roles: []string{"tlsc-admin"}}, {ID: 11, Name: "leads"}},
			},
			{
				User:   store.User{ID: 2, Username: "bob", FirstName: "Bob B", IsActive: false},
				Groups: []store.GroupRef{},
			},
		},
	}, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListUsers(context.Background(), manager, rbacdomain.UserListQuery{})
	require.NoError(t, err)
	got := res.Items
	require.Len(t, got, 2)
	assert.Equal(t, 2, res.Total)

	assert.Equal(t, int64(1), got[0].ID)
	assert.Equal(t, "alice", got[0].Username)
	assert.Equal(t, "Alice A", got[0].FirstName)
	assert.Equal(t, "", got[0].LastName)
	assert.True(t, got[0].IsActive)
	require.NotNil(t, got[0].LastLogin)
	assert.Equal(t, last.UTC(), got[0].LastLogin.UTC())
	require.Len(t, got[0].Groups, 2)
	assert.Equal(t, rbacdomain.GroupRef{ID: 10, Name: "dev", Roles: []string{"tlsc-admin"}}, got[0].Groups[0])
	assert.Equal(t, rbacdomain.GroupRef{ID: 11, Name: "leads", Roles: []string{}}, got[0].Groups[1],
		"a group with no roles must serialise its roles as []")

	assert.False(t, got[1].IsActive)
	assert.Nil(t, got[1].LastLogin, "never-logged-in user → JSON null")
	require.NotNil(t, got[1].Groups, "no-groups user must serialise as []")
	assert.Empty(t, got[1].Groups)
}

func TestService_GetUser_ReturnsNotFound(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{notFoundOnGetID: true}, audit.NewRecorder(audit.Privacy{}, false, nil))

	_, err := svc.GetUser(context.Background(), manager, "nobody")
	assert.ErrorIs(t, err, rbacdomain.ErrUserNotFound,
		"an unknown username is the domain's own not-found")
}

func TestService_GetUser_ReturnsSingleUser(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{
		byID: map[int64]store.UserWithGroups{
			42: {
				User:   store.User{ID: 42, Username: "alice", FirstName: "Alice A", IsActive: true},
				Groups: []store.GroupRef{{ID: 1, Name: "dev"}},
			},
		},
	}, audit.NewRecorder(audit.Privacy{}, false, nil))

	got, err := svc.GetUser(context.Background(), manager, "alice")
	require.NoError(t, err)
	assert.Equal(t, int64(42), got.ID)
	require.Len(t, got.Groups, 1)
	assert.Equal(t, "dev", got.Groups[0].Name)
}

func TestService_PropagatesInfrastructureError(t *testing.T) {
	boom := errors.New("db is down")
	svc := rbacdomain.NewService(&fakeStore{err: boom}, audit.NewRecorder(audit.Privacy{}, false, nil))

	_, err := svc.ListUsers(context.Background(), manager, rbacdomain.UserListQuery{})
	assert.ErrorIs(t, err, boom,
		"non-sentinel errors propagate so handlers can log and 500")
}

func TestService_ListSimpleGroups(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{
		listGroups: []store.GroupSummary{
			{ID: 1, Name: "dev"},
			{ID: 2, Name: "ops"},
		},
	}, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListSimpleGroups(context.Background(), model.Principal{ID: 1}, rbacdomain.ListQuery{})
	require.NoError(t, err)
	got := res.Items
	require.Len(t, got, 2)
	assert.Equal(t, "dev", got[0].Name)
	assert.Equal(t, "ops", got[1].Name)
}

func TestService_ListSimpleGroups_EmptyReturnsEmptySlice(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{listGroups: nil}, audit.NewRecorder(audit.Privacy{}, false, nil))
	res, err := svc.ListSimpleGroups(context.Background(), model.Principal{ID: 1}, rbacdomain.ListQuery{})
	require.NoError(t, err)
	require.NotNil(t, res.Items, "empty list must be non-nil so JSON marshals as []")
	assert.Empty(t, res.Items)
}

func TestService_ListGroups_CarriesTheMemberCount(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{
		listGroups: []store.GroupSummary{
			{ID: 1, Name: "dev", UserCount: 2},
			{ID: 2, Name: "qa"},
		},
	}, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListGroups(context.Background(), manager, rbacdomain.GroupListQuery{})
	require.NoError(t, err)
	require.Len(t, res.Items, 2)
	assert.Equal(t, 2, res.Total)
	assert.Equal(t, "dev", res.Items[0].Name)
	assert.Equal(t, 2, res.Items[0].UserCount)
	assert.Zero(t, res.Items[1].UserCount)
}

func TestService_ListQuery_IsNormalisedBeforeTheStore(t *testing.T) {
	fake := &fakeStore{groupByID: map[int64]store.GroupWithDetails{4: {Group: store.Group{ID: 4, Slug: "dev", Name: "Dev"}}}}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	_, err := svc.ListUsers(context.Background(), manager, rbacdomain.UserListQuery{
		ListQuery: rbacdomain.ListQuery{
			Search: "  ali  ",
			Sort:   listing.Sort{Key: "last_login", Desc: true},
			Page:   listing.Page{Limit: 1000, Offset: 10},
		},
		ExcludeGroup: "dev",
	})
	require.NoError(t, err)
	assert.Equal(t, store.UserListParams{
		Search:           "ali",
		SearchGroupNames: true,
		ExcludeGroupID:   4,
		Sort:             store.UserSortLastLogin,
		Desc:             true,
		Window:           store.Window{Limit: listing.MaxLimit, Offset: 10},
	}, fake.userParams)

	_, err = svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{Search: "dev"}})
	require.NoError(t, err)
	assert.False(t, fake.userParams.SearchGroupNames,
		"the open user list must not reveal who is in which group through its search")

	_, err = svc.ListGroups(context.Background(), manager, rbacdomain.GroupListQuery{})
	require.NoError(t, err)
	assert.Equal(t, store.GroupSortName, fake.groupParams.Sort)
	assert.Equal(t, listing.DefaultLimit, fake.groupParams.Window.Limit)
}

func TestService_OpenLists_SortOnlyByWhatTheyShow(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{noManageRBAC: true}, audit.NewRecorder(audit.Privacy{}, false, nil))
	var inv *listing.InvalidError

	for _, key := range []string{"last_login", "is_active", "id"} {
		_, err := svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{Sort: listing.Sort{Key: key}}})
		require.ErrorAs(t, err, &inv, "ordering by %s would reveal it without showing it", key)
	}
	for _, key := range []string{"user_count", "id"} {
		_, err := svc.ListSimpleGroups(context.Background(), model.Principal{ID: 1}, rbacdomain.ListQuery{Sort: listing.Sort{Key: key}})
		require.ErrorAs(t, err, &inv, "ordering by %s would reveal it without showing it", key)
	}
	for _, key := range []string{"username", "first_name", "last_name"} {
		_, err := svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{Sort: listing.Sort{Key: key}}})
		require.NoError(t, err, key)
	}
}

func TestService_ListQuery_RejectsUnknownSortKeys(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{}, audit.NewRecorder(audit.Privacy{}, false, nil))
	var inv *listing.InvalidError

	_, err := svc.ListUsers(context.Background(), manager, rbacdomain.UserListQuery{ListQuery: rbacdomain.ListQuery{Sort: listing.Sort{Key: "password_hash"}}})
	require.ErrorAs(t, err, &inv)

	_, err = svc.ListSimpleGroups(context.Background(), model.Principal{ID: 1}, rbacdomain.ListQuery{Sort: listing.Sort{Key: "members"}})
	require.ErrorAs(t, err, &inv)
}

func TestService_GetGroup_NotFound(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{groupNotFound: true}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, err := svc.GetGroup(context.Background(), manager, "missing")
	assert.ErrorIs(t, err, rbacdomain.ErrGroupNotFound)
}

func TestService_GetGroup_BySlug(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{groupByID: map[int64]store.GroupWithDetails{
		3: {Group: store.Group{ID: 3, Slug: "dev", Name: "Developers"}, UserCount: 2},
	}}, audit.NewRecorder(audit.Privacy{}, false, nil))
	g, err := svc.GetGroup(context.Background(), manager, "dev")
	require.NoError(t, err)
	assert.Equal(t, int64(3), g.ID)
	assert.Equal(t, "dev", g.Slug)
	assert.Equal(t, "Developers", g.Name)
}

func TestService_CreateGroup_HappyPath(t *testing.T) {
	fake := &fakeStore{}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	g, fieldErrs, err := svc.CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Slug: "qa", Name: "  QA team  "})
	require.NoError(t, err)
	assert.Empty(t, fieldErrs)
	assert.Equal(t, "qa", g.Slug)
	assert.Equal(t, "qa", fake.createdGroupSlug)
	assert.Equal(t, "QA team", fake.createdGroupName, "the name is trimmed before it reaches the store")
}

func TestService_CreateGroup_SlugFormat(t *testing.T) {
	for _, bad := range []string{"Nginx", "my_source", "1abc", "abc-", "-", strings.Repeat("a", 64)} {
		fake := &fakeStore{}
		_, fieldErrs, err := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Slug: bad, Name: "QA"})
		require.NoError(t, err)
		assert.Contains(t, fieldErrs["slug"], "must be 1 to 63", bad)
		assert.Empty(t, fake.createdGroupSlug, bad)
	}
}

func TestService_CreateGroup_GeneratesTheSlug(t *testing.T) {
	fake := &fakeStore{}
	g, fieldErrs, err := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Name: "Platform Team"})
	require.NoError(t, err)
	assert.Empty(t, fieldErrs)
	assert.Equal(t, "platform-team", g.Slug)

	fake = &fakeStore{takenSlugs: map[string]bool{"platform-team": true}}
	g, _, err = rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Name: "Platform Team"})
	require.NoError(t, err)
	assert.Equal(t, "platform-team-2", g.Slug)

	fake = &fakeStore{}
	g, _, err = rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)).CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Name: "Разработчики"})
	require.NoError(t, err)
	assert.Regexp(t, `^grp-[a-z0-9]{5}$`, g.Slug)
}

func TestService_CreateGroup_SlugTaken(t *testing.T) {
	svc := rbacdomain.NewService(&fakeStore{groupCreateErr: store.ErrGroupSlugTaken}, audit.NewRecorder(audit.Privacy{}, false, nil))
	_, _, err := svc.CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Slug: "dev", Name: "Dev"})
	assert.ErrorIs(t, err, rbacdomain.ErrGroupSlugTaken)
}

func TestService_CreateGroup_NameRules(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", "name is required"},
		{"whitespace only", "   ", "name is required"},
		{"too long", strings.Repeat("a", 65), "name must be 64 chars or fewer"},
		{"invisible character", "de​v", "name contains invalid characters"},
		{"control character", "de\x01v", "name contains invalid characters"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake := &fakeStore{}
			svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

			_, fieldErrs, err := svc.CreateGroup(context.Background(), manager, rbacdomain.CreateGroupInput{Slug: "qa", Name: tc.in})
			require.NoError(t, err)
			assert.Equal(t, tc.want, fieldErrs["name"])
			assert.Empty(t, fake.createdGroupName, "a rejected name must never reach the store")
		})
	}
}

func groupFake(id int64, slug string) *fakeStore {
	return &fakeStore{groupByID: map[int64]store.GroupWithDetails{id: {Group: store.Group{ID: id, Slug: slug, Name: slug}}}}
}

func TestService_UpdateGroupName_PassThrough(t *testing.T) {
	fake := groupFake(42, "qa")
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	_, fieldErrs, err := svc.UpdateGroupName(context.Background(), manager, "qa", "qa2", "")
	require.NoError(t, err)
	assert.Empty(t, fieldErrs)
	assert.Equal(t, int64(42), fake.updatedGroupID)
	assert.Equal(t, "qa2", fake.updatedGroupName)
}

func TestService_UpdateGroupName_UsesTheLimit(t *testing.T) {
	fake := groupFake(42, "qa")
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	_, fieldErrs, err := svc.UpdateGroupName(context.Background(), manager, "qa", strings.Repeat("a", 65), "")
	require.NoError(t, err)
	assert.Equal(t, "name must be 64 chars or fewer", fieldErrs["name"])
	assert.Empty(t, fake.updatedGroupName)
}

func TestService_WithoutManageRBAC_EverythingIsForbidden(t *testing.T) {
	ctx := context.Background()
	outsider := model.Principal{ID: 9, Username: "outsider"}

	newFake := func() *fakeStore {
		return &fakeStore{
			noManageRBAC:   true,
			nothingVisible: true,
			byID:           map[int64]store.UserWithGroups{7: {User: store.User{ID: 7}}},
			groupByID:      map[int64]store.GroupWithDetails{1: {Group: store.Group{ID: 1, Slug: "dev", Name: "dev"}}},
		}
	}

	cases := map[string]func(svc rbacdomain.Service) error{
		"ListUsers": func(s rbacdomain.Service) error {
			_, err := s.ListUsers(ctx, outsider, rbacdomain.UserListQuery{})
			return err
		},
		"GetUser": func(s rbacdomain.Service) error { _, err := s.GetUser(ctx, outsider, "bob"); return err },
		"ListGroups": func(s rbacdomain.Service) error {
			_, err := s.ListGroups(ctx, outsider, rbacdomain.GroupListQuery{})
			return err
		},
		"ListGroupMembers": func(s rbacdomain.Service) error {
			_, err := s.ListGroupMembers(ctx, outsider, "dev", rbacdomain.ListQuery{})
			return err
		},
		"GetGroup": func(s rbacdomain.Service) error { _, err := s.GetGroup(ctx, outsider, "dev"); return err },
		"CreateGroup": func(s rbacdomain.Service) error {
			_, _, err := s.CreateGroup(ctx, outsider, rbacdomain.CreateGroupInput{Name: "qa"})
			return err
		},
		"UpdateGroupName": func(s rbacdomain.Service) error {
			_, _, err := s.UpdateGroupName(ctx, outsider, "dev", "qa", "")
			return err
		},
		"ListGlobalRoleBindings": func(s rbacdomain.Service) error {
			_, err := s.ListGlobalRoleBindings(ctx, outsider, rolebinding.Query{})
			return err
		},
		"GrantGlobalRole": func(s rbacdomain.Service) error {
			_, _, _, err := s.GrantGlobalRole(ctx, outsider, rolebinding.Subject{Kind: "user", Name: "bob"}, "tlsc-admin", rolebinding.Options{})
			return err
		},
		"DeleteGroup":          func(s rbacdomain.Service) error { return s.DeleteGroup(ctx, outsider, "dev", "") },
		"AddUsersToGroup":      func(s rbacdomain.Service) error { return s.AddUsersToGroup(ctx, outsider, "dev", []string{"bob"}) },
		"RemoveUsersFromGroup": func(s rbacdomain.Service) error { return s.RemoveUsersFromGroup(ctx, outsider, "dev", []string{"bob"}) },
		"ListRoles":            func(s rbacdomain.Service) error { _, err := s.ListRoles(ctx, outsider); return err },
		"GetRole": func(s rbacdomain.Service) error {
			_, err := s.GetRole(ctx, outsider, "global", "tlsc-admin")
			return err
		},
		"GrantGlobalRoleToGroup": func(s rbacdomain.Service) error { return s.GrantGlobalRoleToGroup(ctx, outsider, "dev", "tlsc-admin") },
		"RevokeGlobalRoleFromGroup": func(s rbacdomain.Service) error {
			return s.RevokeGlobalRoleFromGroup(ctx, outsider, "dev", "tlsc-admin")
		},
		"GrantGlobalRoleToUser": func(s rbacdomain.Service) error { return s.GrantGlobalRoleToUser(ctx, outsider, "bob", "tlsc-admin") },
		"RevokeGlobalRoleFromUser": func(s rbacdomain.Service) error {
			return s.RevokeGlobalRoleFromUser(ctx, outsider, "bob", "tlsc-admin")
		},
	}

	for name, call := range cases {
		t.Run(name, func(t *testing.T) {
			fake := newFake()
			err := call(rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil)))
			assert.ErrorIs(t, err, rbacdomain.ErrForbidden)
			assert.Empty(t, fake.createdGroupName)
			assert.Zero(t, fake.deletedGroupID)
			assert.Zero(t, fake.grantedGroupID)
			assert.Zero(t, fake.grantedUserID)
			assert.Zero(t, fake.addUsersGroupID)
			assert.Zero(t, fake.removedGroupID)
		})
	}
}

func TestService_SimpleLists_NeedNoManageRBAC(t *testing.T) {
	fake := &fakeStore{
		noManageRBAC: true,
		listUsers:    []store.User{{ID: 1, Username: "alice"}},
		listGroups:   []store.GroupSummary{{ID: 1, Name: "dev"}},
	}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	users, err := svc.ListSimpleUsers(context.Background(), model.Principal{ID: 1}, rbacdomain.SimpleUserQuery{ListQuery: rbacdomain.ListQuery{}})
	require.NoError(t, err)
	assert.Len(t, users.Items, 1)

	groups, err := svc.ListSimpleGroups(context.Background(), model.Principal{ID: 1}, rbacdomain.ListQuery{})
	require.NoError(t, err)
	assert.Len(t, groups.Items, 1)
}

func TestService_DeleteGroup_PassThrough(t *testing.T) {
	fake := groupFake(42, "qa")
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	require.NoError(t, svc.DeleteGroup(context.Background(), manager, "qa", ""))
	assert.Equal(t, int64(42), fake.deletedGroupID)
}

func TestService_ListGroupMembers(t *testing.T) {
	last := time.Date(2026, 5, 15, 12, 0, 0, 0, time.UTC)
	fake := &fakeStore{
		groupByID: map[int64]store.GroupWithDetails{3: {Group: store.Group{ID: 3, Slug: "dev", Name: "dev"}, UserCount: 1}},
		members:   []store.GroupMember{{ID: 10, Username: "alice", IsActive: true, LastLoginAt: &last}},
	}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	res, err := svc.ListGroupMembers(context.Background(), manager, "dev", rbacdomain.ListQuery{
		Search: "ali",
		Sort:   listing.Sort{Key: "last_login", Desc: true},
	})
	require.NoError(t, err)
	require.Len(t, res.Items, 1)
	assert.Equal(t, "alice", res.Items[0].Username)
	assert.True(t, res.Items[0].IsActive)
	assert.Equal(t, store.GroupMemberListParams{
		GroupID: 3,
		Search:  "ali",
		Sort:    store.UserSortLastLogin,
		Desc:    true,
		Window:  store.Window{Limit: listing.DefaultLimit},
	}, fake.memberParams)

	_, err = svc.ListGroupMembers(context.Background(), manager, "missing", rbacdomain.ListQuery{})
	assert.ErrorIs(t, err, rbacdomain.ErrGroupNotFound, "a missing group is not an empty one")

	var inv *listing.InvalidError
	_, err = svc.ListGroupMembers(context.Background(), manager, "dev", rbacdomain.ListQuery{Sort: listing.Sort{Key: "id"}})
	require.ErrorAs(t, err, &inv)
}

func TestService_ListGroupMembers_ProviderNeedsReadUser(t *testing.T) {
	fake := &fakeStore{
		groupByID: map[int64]store.GroupWithDetails{3: {Group: store.Group{ID: 3, Slug: "dev", Name: "dev"}, UserCount: 1}},
		members:   []store.GroupMember{{ID: 10, Username: "alice", Provider: "github", ProviderLogin: "octo-cat"}},
	}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))
	list := func(perms ...string) rbacdomain.GroupMember {
		caller := manager
		caller.TokenScope = &common.TokenScope{Global: perms}
		res, err := svc.ListGroupMembers(context.Background(), caller, "dev", rbacdomain.ListQuery{})
		require.NoError(t, err)
		require.Len(t, res.Items, 1)
		assert.Equal(t, "alice", res.Items[0].Username)
		return res.Items[0]
	}

	hidden := list(rbac.PermGlobalReadGroup)
	assert.Empty(t, hidden.Provider)
	assert.Empty(t, hidden.ProviderLogin)

	shown := list(rbac.PermGlobalReadGroup, rbac.PermGlobalReadUser)
	assert.Equal(t, "github", shown.Provider)
	assert.Equal(t, "octo-cat", shown.ProviderLogin)
}

func TestService_AddUsersToGroup_ResolvesUsernames(t *testing.T) {
	fake := &fakeStore{groupByID: map[int64]store.GroupWithDetails{
		3: {Group: store.Group{ID: 3, Slug: "dev", Name: "Dev"}},
	}}
	svc := rbacdomain.NewService(fake, audit.NewRecorder(audit.Privacy{}, false, nil))

	require.NoError(t, svc.AddUsersToGroup(context.Background(), manager, "dev", []string{"bob"}))
	assert.Equal(t, []int64{7}, fake.addUsersIDs)

	fake.addUsersIDs = nil
	err := svc.AddUsersToGroup(context.Background(), manager, "dev", []string{"bob", "nobody"})
	assert.ErrorIs(t, err, rbacdomain.ErrUserNotFound)
	assert.Nil(t, fake.addUsersIDs, "one unknown name stops the whole change")
}

type fakeTx struct {
	store.Store
	f *fakeStore
}

func (f *fakeStore) WithTx(_ context.Context, fn func(tx store.Store) error) error {
	return fn(fakeTx{f: f})
}

func (t fakeTx) ListUserGroupIDs(ctx context.Context, userID int64) ([]int64, error) {
	return t.f.ListUserGroupIDs(ctx, userID)
}

func (t fakeTx) ListGlobalRoleBindingsForSubject(ctx context.Context, userID int64, groupIDs []int64) ([]store.GlobalRoleBinding, error) {
	return t.f.ListGlobalRoleBindingsForSubject(ctx, userID, groupIDs)
}

func (t fakeTx) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (t fakeTx) InsertAuditEvent(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	t.f.audited = append(t.f.audited, e.Action)
	return e, nil
}

func (t fakeTx) InsertAuditEvents(_ context.Context, events []store.AuditEvent) ([]store.AuditEvent, error) {
	for _, e := range events {
		t.f.audited = append(t.f.audited, e.Action)
	}
	return events, nil
}

func (t fakeTx) LockServiceAccountGraph(context.Context) error { return nil }

func (t fakeTx) InsertAuditDeletion(context.Context, store.AuditTarget) error { return nil }

func (t fakeTx) AfterCommit(fn func()) { fn() }

func (t fakeTx) ListAllGroupMembers(context.Context, int64) ([]store.GroupMember, error) {
	return nil, nil
}

func (t fakeTx) GrantRoleBinding(ctx context.Context, o store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, bool, error) {
	return t.f.GrantRoleBinding(ctx, o, key)
}

func (t fakeTx) GetRoleBinding(_ context.Context, _ store.RoleBindingObject, key store.RoleBindingKey) (store.RoleBindingRow, error) {
	return store.RoleBindingRow{Role: key.Role}, nil
}

func (t fakeTx) LockRoleBindings(context.Context, store.RoleBindingObject, int64) error { return nil }

func (t fakeTx) SetGroupManagedBy(context.Context, int64, string) error { return nil }

func (t fakeTx) RevokeRoleBinding(ctx context.Context, _ store.RoleBindingObject, key store.RoleBindingKey) (int, error) {
	var err error
	if key.GroupID != nil {
		err = t.f.RevokeGlobalRoleFromGroup(ctx, *key.GroupID, key.Role)
	} else {
		err = t.f.RevokeGlobalRoleFromUser(ctx, *key.UserID, key.Role)
	}
	return 1, err
}

func (t fakeTx) CreateGroup(ctx context.Context, slug, name string) (store.Group, error) {
	return t.f.CreateGroup(ctx, slug, name)
}

func (t fakeTx) UpdateGroupName(ctx context.Context, id int64, name string) error {
	return t.f.UpdateGroupName(ctx, id, name)
}

func (t fakeTx) DeleteGroup(ctx context.Context, id int64) error { return t.f.DeleteGroup(ctx, id) }

func (t fakeTx) AddUsersToGroup(ctx context.Context, id int64, ids []int64) error {
	return t.f.AddUsersToGroup(ctx, id, ids)
}

func (t fakeTx) RemoveUsersFromGroup(ctx context.Context, id int64, ids []int64) error {
	return t.f.RemoveUsersFromGroup(ctx, id, ids)
}

func (t fakeTx) LockGroup(context.Context, int64) error { return nil }

func (t fakeTx) GetGroupWithDetailsByID(ctx context.Context, id int64) (store.GroupWithDetails, error) {
	return t.f.GetGroupWithDetailsByID(ctx, id)
}

func (t fakeTx) GetGroupByID(ctx context.Context, id int64) (store.Group, error) {
	g, err := t.f.GetGroupWithDetailsByID(ctx, id)
	return g.Group, err
}

func (t fakeTx) ListGroupMemberRefs(context.Context, int64) ([]store.MemberRef, error) {
	return nil, nil
}

func (t fakeTx) ListBindingsHeldBy(context.Context, *int64, *int64) ([]store.HeldBinding, error) {
	return nil, nil
}

func (f *fakeStore) SetGroupManagedBy(context.Context, int64, string) error {
	return nil
}
