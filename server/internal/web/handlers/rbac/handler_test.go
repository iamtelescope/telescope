package rbac_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
)

type fakeSvc struct {
	grantedSubject rolebinding.Subject
	revokedSubject rolebinding.Subject
	globalRoleErrs rbacdomain.FieldErrors
	simple         []rbacdomain.SimpleUser
	users          []rbacdomain.UserAccess
	byID           map[int64]rbacdomain.UserAccess
	err            error
	notFound       bool

	simpleGroups   []rbacdomain.SimpleGroup
	groups         []rbacdomain.Group
	groupBySlug    map[string]rbacdomain.Group
	groupNotFound  bool
	createGroupErr error
	updateGroupErr error
	deleteGroupErr error
	createdSlug    string
	createdName    string
	updatedSlug    string
	updatedName    string
	deletedSlug    string
	addUsersErr    error
	addedGroup     string
	addedUsers     []string
	roles          []rbacdomain.Role
	roleByKey      map[string]rbacdomain.Role
	roleNotFound   bool
	removeUsersErr error
	removedGroup   string
	removedUsers   []string
	grantErr       error
	grantedGroup   string
	grantedRole    string
	revokeErr      error
	revokedGroup   string
	revokedRole    string
	grantedUser    string
	revokedUser    string

	forbidden       bool
	lastQuery       rbacdomain.ListQuery
	lastExclude     string
	members         []rbacdomain.GroupMember
	membersGroup    string
	listErr         error
	createFieldErrs rbacdomain.FieldErrors
	updateFieldErrs rbacdomain.FieldErrors
}

func page[T any](items []T) listing.Result[T] {
	if items == nil {
		items = []T{}
	}
	return listing.Result[T]{Items: items, Total: len(items)}
}

func (f *fakeSvc) ListSimpleUsers(_ context.Context, _ model.Principal, q rbacdomain.SimpleUserQuery) (listing.Result[rbacdomain.SimpleUser], error) {
	f.lastQuery = q.ListQuery
	if f.err != nil {
		return listing.Result[rbacdomain.SimpleUser]{}, f.err
	}
	if f.listErr != nil {
		return listing.Result[rbacdomain.SimpleUser]{}, f.listErr
	}
	return page(f.simple), nil
}

func (f *fakeSvc) ListUsers(_ context.Context, _ model.Principal, q rbacdomain.UserListQuery) (listing.Result[rbacdomain.UserAccess], error) {
	f.lastQuery = q.ListQuery
	f.lastExclude = q.ExcludeGroup
	if f.forbidden {
		return listing.Result[rbacdomain.UserAccess]{}, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return listing.Result[rbacdomain.UserAccess]{}, f.err
	}
	if f.listErr != nil {
		return listing.Result[rbacdomain.UserAccess]{}, f.listErr
	}
	return page(f.users), nil
}

func (f *fakeSvc) GetUser(_ context.Context, _ model.Principal, username string) (rbacdomain.UserAccess, error) {
	if f.forbidden {
		return rbacdomain.UserAccess{}, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return rbacdomain.UserAccess{}, f.err
	}
	if f.notFound {
		return rbacdomain.UserAccess{}, store.ErrNotFound
	}
	for _, u := range f.byID {
		if u.Username == username {
			return u, nil
		}
	}
	return rbacdomain.UserAccess{}, rbacdomain.ErrUserNotFound
}

func (f *fakeSvc) ListSimpleGroups(_ context.Context, _ model.Principal, q rbacdomain.ListQuery) (listing.Result[rbacdomain.SimpleGroup], error) {
	f.lastQuery = q
	if f.err != nil {
		return listing.Result[rbacdomain.SimpleGroup]{}, f.err
	}
	return page(f.simpleGroups), nil
}

func (f *fakeSvc) ListSubjects(_ context.Context, _ model.Principal, _ rbacdomain.SubjectQuery) (listing.Result[rbacdomain.SubjectSummary], error) {
	return listing.Result[rbacdomain.SubjectSummary]{}, f.err
}

func (f *fakeSvc) ListGroups(_ context.Context, _ model.Principal, gq rbacdomain.GroupListQuery) (listing.Result[rbacdomain.Group], error) {
	f.lastQuery = gq.ListQuery
	if f.forbidden {
		return listing.Result[rbacdomain.Group]{}, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return listing.Result[rbacdomain.Group]{}, f.err
	}
	return page(f.groups), nil
}

func (f *fakeSvc) ListGroupMembers(_ context.Context, _ model.Principal, slug string, q rbacdomain.ListQuery) (listing.Result[rbacdomain.GroupMember], error) {
	f.lastQuery = q
	f.membersGroup = slug
	if f.forbidden {
		return listing.Result[rbacdomain.GroupMember]{}, rbacdomain.ErrForbidden
	}
	if f.groupNotFound {
		return listing.Result[rbacdomain.GroupMember]{}, store.ErrNotFound
	}
	return page(f.members), nil
}

func (f *fakeSvc) GetGroup(_ context.Context, _ model.Principal, slug string) (rbacdomain.Group, error) {
	if f.forbidden {
		return rbacdomain.Group{}, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return rbacdomain.Group{}, f.err
	}
	if f.groupNotFound {
		return rbacdomain.Group{}, store.ErrNotFound
	}
	g, ok := f.groupBySlug[slug]
	if !ok {
		return rbacdomain.Group{}, store.ErrNotFound
	}
	return g, nil
}

func (f *fakeSvc) CreateGroup(_ context.Context, _ model.Principal, in rbacdomain.CreateGroupInput) (rbacdomain.Group, rbacdomain.FieldErrors, error) {
	if f.forbidden {
		return rbacdomain.Group{}, nil, rbacdomain.ErrForbidden
	}
	if f.createGroupErr != nil {
		return rbacdomain.Group{}, nil, f.createGroupErr
	}
	if len(f.createFieldErrs) > 0 {
		return rbacdomain.Group{}, f.createFieldErrs, nil
	}
	f.createdSlug = in.Slug
	f.createdName = in.Name
	if in.Slug == "" {
		return rbacdomain.Group{Slug: "generated", Name: in.Name}, nil, nil
	}
	return rbacdomain.Group{Slug: in.Slug, Name: in.Name}, nil, nil
}

func (f *fakeSvc) UpdateGroupName(_ context.Context, _ model.Principal, slug, name, _ string) (rbacdomain.Group, rbacdomain.FieldErrors, error) {
	if f.forbidden {
		return rbacdomain.Group{}, nil, rbacdomain.ErrForbidden
	}
	f.updatedSlug = slug
	f.updatedName = name
	if len(f.updateFieldErrs) > 0 {
		return rbacdomain.Group{}, f.updateFieldErrs, nil
	}
	return rbacdomain.Group{Slug: slug, Name: name}, nil, f.updateGroupErr
}

func (f *fakeSvc) AddGroupMembers(context.Context, model.Principal, string, []rolebinding.Subject, bool) ([]rbacdomain.GroupMember, rbacdomain.FieldErrors, error) {
	return nil, nil, nil
}

func (f *fakeSvc) RemoveGroupMembers(context.Context, model.Principal, string, []rolebinding.Subject, []string) (rbacdomain.FieldErrors, error) {
	return nil, nil
}

func (f *fakeSvc) SetGroupMembers(context.Context, model.Principal, string, rbacdomain.MemberSetInput) (rbacdomain.MemberSetResult, rbacdomain.FieldErrors, error) {
	return rbacdomain.MemberSetResult{}, nil, nil
}

func (f *fakeSvc) GroupMembersRevision(context.Context, model.Principal, string) (string, error) {
	return "", nil
}

func (f *fakeSvc) SetGlobalRoleManager(context.Context, model.Principal, rolebinding.Subject, string, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetGlobalRoleBindingManager(context.Context, model.Principal, string, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetGlobalRoleBindings(context.Context, model.Principal, rolebinding.SetInput) (rolebinding.SetResult, rbacdomain.FieldErrors, error) {
	return rolebinding.SetResult{}, nil, nil
}

func (f *fakeSvc) GlobalRoleBindingRevision(context.Context, model.Principal) (string, error) {
	return "", nil
}

func (f *fakeSvc) ListGlobalRoleBindings(context.Context, model.Principal, rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
	return listing.Result[rolebinding.Binding]{}, nil
}

func (f *fakeSvc) ListSubjectRoleBindings(context.Context, model.Principal, rolebinding.Subject, rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
	return listing.Result[rolebinding.Binding]{}, nil
}

func (f *fakeSvc) GrantGlobalRole(_ context.Context, _ model.Principal, s rolebinding.Subject, role string, _ rolebinding.Options) (rolebinding.Binding, bool, rbacdomain.FieldErrors, error) {
	if f.forbidden {
		return rolebinding.Binding{}, false, nil, rbacdomain.ErrForbidden
	}
	f.grantedSubject = s
	f.grantedRole = role
	return rolebinding.Binding{}, false, f.globalRoleErrs, f.grantErr
}

func (f *fakeSvc) RevokeGlobalRole(_ context.Context, _ model.Principal, s rolebinding.Subject, role string, _ rolebinding.Options) (rbacdomain.FieldErrors, error) {
	if f.forbidden {
		return nil, rbacdomain.ErrForbidden
	}
	f.revokedSubject = s
	f.revokedRole = role
	return f.globalRoleErrs, f.revokeErr
}

func (f *fakeSvc) DeleteGroup(_ context.Context, _ model.Principal, slug, _ string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.deletedSlug = slug
	return f.deleteGroupErr
}

func (f *fakeSvc) AddUsersToGroup(_ context.Context, _ model.Principal, slug string, usernames []string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.addedGroup = slug
	f.addedUsers = usernames
	return f.addUsersErr
}

func (f *fakeSvc) GrantableGlobalRoles(context.Context, model.Principal) ([]rbac.GrantableRole, error) {
	return nil, nil
}

func (f *fakeSvc) ListRolesPage(ctx context.Context, u model.Principal, _ rbacdomain.RoleListQuery) (listing.Result[rbacdomain.Role], error) {
	roles, err := f.ListRoles(ctx, u)
	return listing.Result[rbacdomain.Role]{Items: roles, Total: len(roles)}, err
}

func (f *fakeSvc) ListRoles(_ context.Context, _ model.Principal) ([]rbacdomain.Role, error) {
	if f.forbidden {
		return nil, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return nil, f.err
	}
	return f.roles, nil
}

func (f *fakeSvc) GetRole(_ context.Context, _ model.Principal, kind, name string) (rbacdomain.Role, error) {
	if f.forbidden {
		return rbacdomain.Role{}, rbacdomain.ErrForbidden
	}
	if f.err != nil {
		return rbacdomain.Role{}, f.err
	}
	if f.roleNotFound {
		return rbacdomain.Role{}, rbacdomain.ErrRoleNotFound
	}
	r, ok := f.roleByKey[kind+"/"+name]
	if !ok {
		return rbacdomain.Role{}, rbacdomain.ErrRoleNotFound
	}
	return r, nil
}

func (f *fakeSvc) RemoveUsersFromGroup(_ context.Context, _ model.Principal, slug string, usernames []string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.removedGroup = slug
	f.removedUsers = usernames
	return f.removeUsersErr
}

func (f *fakeSvc) GrantGlobalRoleToGroup(_ context.Context, _ model.Principal, slug string, role string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.grantedGroup = slug
	f.grantedRole = role
	return f.grantErr
}

func (f *fakeSvc) RevokeGlobalRoleFromGroup(_ context.Context, _ model.Principal, slug string, role string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.revokedGroup = slug
	f.revokedRole = role
	return f.revokeErr
}

func (f *fakeSvc) GrantGlobalRoleToUser(_ context.Context, _ model.Principal, username string, role string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.grantedUser = username
	f.grantedRole = role
	return f.grantErr
}

func (f *fakeSvc) RevokeGlobalRoleFromUser(_ context.Context, _ model.Principal, username string, role string) error {
	if f.forbidden {
		return rbacdomain.ErrForbidden
	}
	f.revokedUser = username
	f.revokedRole = role
	return f.revokeErr
}

type fakeLookup struct {
	users map[int64]store.User
	err   error
}

func (f *fakeLookup) GetByID(_ context.Context, id int64) (store.User, error) {
	if f.err != nil {
		return store.User{}, f.err
	}
	u, ok := f.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func asUser(id int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := common.WithUserInfo(c.Request.Context(), &common.UserInfo{
			ID: id, Username: "test",
		})
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

func newEngine(t *testing.T, svc rbacdomain.Service, _ *fakeLookup, sessionUser int64, isAdmin bool) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if f, ok := svc.(*fakeSvc); ok && !isAdmin {
		f.forbidden = true
	}
	r := gin.New()
	if sessionUser > 0 {
		r.Use(asUser(sessionUser))
	}
	h := rbachandler.NewHandler(svc, nil)
	h.RegisterRoutes(r)
	return r
}

func TestSimpleUsers_AnyAuthedUser(t *testing.T) {
	svc := &fakeSvc{
		simple: []rbacdomain.SimpleUser{
			{Username: "alice", FirstName: "Alice", LastName: ""},
		},
	}

	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42, Username: "test"}}}
	r := newEngine(t, svc, lookup, 42, false)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/simple-users", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Items []struct {
				Username  string `json:"username"`
				FirstName string `json:"first_name"`
				LastName  string `json:"last_name"`
			} `json:"items"`
			Total int `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.True(t, env.Result)
	require.Len(t, env.Data.Items, 1)
	assert.Equal(t, 1, env.Data.Total)
	assert.Equal(t, "alice", env.Data.Items[0].Username)
	assert.Equal(t, "Alice", env.Data.Items[0].FirstName)
	assert.Equal(t, "", env.Data.Items[0].LastName)
}

func TestUsers_ForwardsTheListQuery(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users?q=ali&sort=last_login&order=desc&limit=5&offset=10", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, rbacdomain.ListQuery{
		Search: "ali",
		Sort:   listing.Sort{Key: "last_login", Desc: true},
		Page:   listing.Page{Limit: 5, Offset: 10},
	}, svc.lastQuery)
	assert.NotContains(t, w.Body.String(), "removed from group", "a list carries no stray message")
}

func TestUsers_InvalidListParamsFailInsideTheEnvelope(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	for query, svcErr := range map[string]error{
		"limit=x":   nil,
		"sort=nope": listing.Invalid("sort", "unknown key %q", "nope"),
	} {
		r := newEngine(t, &fakeSvc{listErr: svcErr}, lookup, 42, true)
		req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/simple-users?"+query, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, query)
		assert.Contains(t, w.Body.String(), `"result":false`, query)
		assert.Contains(t, w.Body.String(), "invalid ", query)
	}
}

func TestUsers_ForbiddenForNonAdmin(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, false)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	var env struct {
		Result bool     `json:"result"`
		Data   any      `json:"data"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Result)
	assert.Nil(t, env.Data, "no user rows leak in the 403 body")
	require.Len(t, env.Errors, 1)
	assert.Equal(t, "insufficient permissions", env.Errors[0])
}

func TestUsers_OKForAdmin(t *testing.T) {
	svc := &fakeSvc{
		users: []rbacdomain.UserAccess{
			{
				ID: 1, Username: "alice", FirstName: "Alice", LastName: "", IsActive: true,
				Groups: []rbacdomain.GroupRef{{ID: 3, Slug: "dev", Name: "dev", Roles: []string{"admin"}}},
			},
			{
				ID: 2, Username: "bob", FirstName: "Bob", LastName: "", IsActive: true,
				Groups: []rbacdomain.GroupRef{},
			},
		},
	}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), `"groups":[]`,
		"bob has no groups; must marshal as []")
	assert.Contains(t, w.Body.String(), `"groups":[{"slug":"dev","name":"dev","roles":["admin"]}]`,
		"alice's group must marshal as {slug, name, roles}")
}

func TestUserByID_NotFoundReturns200WithErrors(t *testing.T) {
	svc := &fakeSvc{notFound: true}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users/nobody", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Result)
	require.Len(t, env.Errors, 1)
	assert.Equal(t, "user not found", env.Errors[0])
}

func TestUserByID_HappyPath(t *testing.T) {
	svc := &fakeSvc{
		byID: map[int64]rbacdomain.UserAccess{
			7: {ID: 7, Username: "alice", FirstName: "Alice", IsActive: true, Groups: []rbacdomain.GroupRef{}},
		},
	}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users/alice", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), `"data":{"username":"alice"`)
	assert.NotContains(t, w.Body.String(), `"id"`, "database keys stay inside the server")
}

func TestUsers_InfrastructureError_Returns200WithErrors(t *testing.T) {
	boom := errors.New("db is down")
	svc := &fakeSvc{err: boom}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Result)
	require.Len(t, env.Errors, 1)
	assert.Equal(t, "internal server error", env.Errors[0])
}

func TestGroups_SimpleGroups_AnyAuthedUser(t *testing.T) {
	svc := &fakeSvc{simpleGroups: []rbacdomain.SimpleGroup{{Name: "dev"}}}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, false)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/simple-groups", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"name":"dev"`)
}

func TestGroups_List_ForbiddenForNonAdmin(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, &fakeSvc{}, lookup, 42, false)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGroups_List_OKForAdmin_RowsCarryTheCountNotTheMembers(t *testing.T) {
	svc := &fakeSvc{
		groups: []rbacdomain.Group{{ID: 1, Slug: "dev", Name: "dev", UserCount: 3}},
	}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"items":[{"slug":"dev","name":"dev","user_count":3}]`)
	assert.NotContains(t, body, `"users"`, "a list row must not pretend to carry its members")
}

func TestGroups_GetByID_NotFound_Returns200(t *testing.T) {
	svc := &fakeSvc{groupNotFound: true}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups/grp-9999", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_Post_FieldErrors_ValidationColumns(t *testing.T) {
	svc := &fakeSvc{createFieldErrs: rbacdomain.FieldErrors{"name": "name is required"}}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups",
		strings.NewReader(`{"name":""}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Result     bool `json:"result"`
		Validation struct {
			Result  bool              `json:"result"`
			Columns map[string]string `json:"columns"`
			Fields  map[string]string `json:"fields"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "name is required", env.Validation.Columns["name"],
		"SPA forms read validation.columns")
	assert.Equal(t, "name is required", env.Validation.Fields["name"],
		"validation.fields mirrors columns for legacy consumers")
}

func TestGroups_Post_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups",
		strings.NewReader(`{"slug":"qa","name":"  qa  "}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"slug":"qa"`)
	assert.Equal(t, "qa", svc.createdSlug)
	assert.Equal(t, "  qa  ", svc.createdName,
		"the handler passes the name through untouched; trimming is the domain's")
}

func TestGroups_Patch_FieldErrors_ValidationColumns(t *testing.T) {
	svc := &fakeSvc{updateFieldErrs: rbacdomain.FieldErrors{"name": "name must be 64 chars or fewer"}}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/rbac/groups/grp-1",
		strings.NewReader(`{"name":"whatever"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `name must be 64 chars or fewer`)
}

func TestGroups_Patch_NotFound(t *testing.T) {
	svc := &fakeSvc{updateGroupErr: store.ErrNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/rbac/groups/grp-9999",
		strings.NewReader(`{"name":"qa2"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_Delete_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/rbac/groups/grp-42", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group deleted"`)
	assert.Equal(t, "grp-42", svc.deletedSlug)
}

func TestGroups_Delete_NotFound(t *testing.T) {
	svc := &fakeSvc{deleteGroupErr: store.ErrNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/rbac/groups/grp-9999", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_AddUsers_ForbiddenForNonAdmin(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, &fakeSvc{}, lookup, 42, false)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-1/add-users",
		strings.NewReader(`{"usernames":["ann"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGroups_AddUsers_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/add-users",
		strings.NewReader(`{"usernames":["ann","ben"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"users added to group"`)
	assert.Equal(t, "grp-5", svc.addedGroup)
	assert.Equal(t, []string{"ann", "ben"}, svc.addedUsers)
}

func TestGroups_AddressedBySlugNamedNew(t *testing.T) {
	svc := &fakeSvc{groupBySlug: map[string]rbacdomain.Group{"new": {ID: 3, Slug: "new", Name: "New hires"}}}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups/new", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"slug":"new"`)
	assert.Contains(t, w.Body.String(), `"name":"New hires"`)
}

func TestGroups_AddUsers_GroupNotFound_Maps200(t *testing.T) {
	svc := &fakeSvc{addUsersErr: store.ErrNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-9999/add-users",
		strings.NewReader(`{"usernames":["ann"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_AddUsers_EmptyIDs_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/add-users",
		strings.NewReader(`{"usernames":[]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code,
		"empty ids is a no-op success")
	assert.Contains(t, w.Body.String(), `"users added to group"`)
	assert.Equal(t, "grp-5", svc.addedGroup)
	assert.Empty(t, svc.addedUsers)
}

func TestRoles_List_ForbiddenForNonAdmin(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, &fakeSvc{}, lookup, 42, false)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/roles", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestRoles_List_OKForAdmin(t *testing.T) {
	svc := &fakeSvc{
		roles: []rbacdomain.Role{
			{Slug: "tlsc-admin", Name: "Admin", Kind: "global", Builtin: true, Permissions: []string{"grant_global_role"}, Users: 1, Groups: 2},
			{Slug: "tlsc-owner", Name: "Owner", Kind: "source", Builtin: true, Permissions: []string{"read"}, Users: 0, Groups: 0},
		},
	}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/roles", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"slug":"tlsc-admin","name":"Admin"`)
	assert.Contains(t, body, `"type":"global"`)
	assert.Contains(t, body, `"users":1`)
	assert.Contains(t, body, `"groups":2`)
	assert.Contains(t, body, `"permissions":["grant_global_role"]`)
}

func TestRoles_GetByKindSlug_Happy(t *testing.T) {
	svc := &fakeSvc{
		roleByKey: map[string]rbacdomain.Role{
			"global/tlsc-admin": {Slug: "tlsc-admin", Name: "Admin", Kind: "global", Builtin: true, Permissions: []string{"grant_global_role"}, Users: 1, Groups: 0},
		},
	}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/roles/global/tlsc-admin", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), `"data":{"slug":"tlsc-admin","name":"Admin","description":"","builtin":true`)
}

func TestRoles_GetByKindSlug_NotFound(t *testing.T) {
	svc := &fakeSvc{roleNotFound: true}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/roles/global/nope", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.Contains(t, body, `role of type global and slug nope does not exist`)
}

func TestGroups_RemoveUsers_ForbiddenForNonAdmin(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, &fakeSvc{}, lookup, 42, false)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-1/remove-users",
		strings.NewReader(`{"usernames":["ann"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGroups_RemoveUsers_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/remove-users",
		strings.NewReader(`{"usernames":["ann","ben"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"users removed from group"`)
	assert.Equal(t, "grp-5", svc.removedGroup)
	assert.Equal(t, []string{"ann", "ben"}, svc.removedUsers)
}

func TestGroups_RemoveUsers_GroupNotFound(t *testing.T) {
	svc := &fakeSvc{removeUsersErr: store.ErrNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-9999/remove-users",
		strings.NewReader(`{"usernames":["ann"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_GrantRole_ForbiddenForNonAdmin(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, &fakeSvc{}, lookup, 42, false)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-1/grant-role",
		strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
}

func TestGroups_GrantRole_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/grant-role",
		strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"Role has been granted"`)
	assert.Equal(t, "grp-5", svc.grantedGroup)
	assert.Equal(t, "admin", svc.grantedRole)
}

func TestGroups_GrantRole_UnknownRole(t *testing.T) {
	svc := &fakeSvc{grantErr: rbacdomain.ErrUnknownGlobalRole}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/grant-role",
		strings.NewReader(`{"role":"galactic-emperor"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), `Unknown global role: galactic-emperor`)
}

func TestGroups_GrantRole_GroupNotFound(t *testing.T) {
	svc := &fakeSvc{grantErr: store.ErrNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-9999/grant-role",
		strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"group not found"`)
}

func TestGroups_RevokeRole_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/revoke-role",
		strings.NewReader(`{"role":"admin"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"Role has been revoked"`)
	assert.Equal(t, "grp-5", svc.revokedGroup)
	assert.Equal(t, "admin", svc.revokedRole)
}

func TestGroups_RevokeRole_UnknownRole(t *testing.T) {
	svc := &fakeSvc{revokeErr: rbacdomain.ErrUnknownGlobalRole}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/groups/grp-5/revoke-role",
		strings.NewReader(`{"role":"galactic-emperor"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `Unknown global role: galactic-emperor`)
}

func TestServiceAccounts_GlobalRole(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	account := rolebinding.Subject{Kind: string(store.RoleBindingSubjectServiceAccount), Name: "ci-bot"}

	t.Run("grant", func(t *testing.T) {
		svc := &fakeSvc{}
		w := httptest.NewRecorder()
		newEngine(t, svc, lookup, 42, true).ServeHTTP(w,
			postRoleRequest("/ui/v1/rbac/service-accounts/ci-bot/grant-role", "tlsc-source-manager"))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"Role has been granted"`)
		assert.Equal(t, account, svc.grantedSubject)
		assert.Equal(t, "tlsc-source-manager", svc.grantedRole)
	})

	t.Run("revoke", func(t *testing.T) {
		svc := &fakeSvc{}
		w := httptest.NewRecorder()
		newEngine(t, svc, lookup, 42, true).ServeHTTP(w,
			postRoleRequest("/ui/v1/rbac/service-accounts/ci-bot/revoke-role", "tlsc-source-manager"))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"Role has been revoked"`)
		assert.Equal(t, account, svc.revokedSubject)
		assert.Equal(t, "tlsc-source-manager", svc.revokedRole)
	})

	t.Run("unknown role", func(t *testing.T) {
		svc := &fakeSvc{globalRoleErrs: rbacdomain.FieldErrors{"role": "unknown"}}
		w := httptest.NewRecorder()
		newEngine(t, svc, lookup, 42, true).ServeHTTP(w,
			postRoleRequest("/ui/v1/rbac/service-accounts/ci-bot/grant-role", "galactic-emperor"))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `Unknown global role: galactic-emperor`)
	})

	t.Run("unknown account", func(t *testing.T) {
		svc := &fakeSvc{globalRoleErrs: rbacdomain.FieldErrors{"subject": "unknown"}}
		w := httptest.NewRecorder()
		newEngine(t, svc, lookup, 42, true).ServeHTTP(w,
			postRoleRequest("/ui/v1/rbac/service-accounts/nobody/grant-role", "tlsc-source-manager"))
		assert.Equal(t, http.StatusOK, w.Code)
		assert.Contains(t, w.Body.String(), `"result":false`)
	})

	t.Run("refused", func(t *testing.T) {
		svc := &fakeSvc{}
		w := httptest.NewRecorder()
		newEngine(t, svc, lookup, 42, false).ServeHTTP(w,
			postRoleRequest("/ui/v1/rbac/service-accounts/ci-bot/grant-role", "tlsc-source-manager"))
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Empty(t, svc.grantedRole)
	})
}

func postRoleRequest(path, role string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"role":"`+role+`"}`))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestUsers_GrantRole_ForbiddenForNonAdmin(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, false)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/alice/grant-role", "admin"))

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Empty(t, svc.grantedUser, "the service must not be reached without grant_global_role")
}

func TestUsers_GrantRole_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/alice/grant-role", "admin"))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"Role has been granted"`)
	assert.Equal(t, "alice", svc.grantedUser)
	assert.Equal(t, "admin", svc.grantedRole)
}

func TestUsers_GrantRole_NotCoveredIsAnEnvelopeError(t *testing.T) {
	notCovered := &rbac.NotCoveredError{Kind: rbac.RoleKindGlobal, Role: rbac.RoleGlobalAuditor, Missing: []string{rbac.PermViewAuditLog}}
	svc := &fakeSvc{grantErr: notCovered}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/alice/grant-role", rbac.RoleGlobalAuditor))

	assert.Equal(t, http.StatusOK, w.Code, "an app refusal is 200 with result false")
	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.Contains(t, w.Body.String(), notCovered.Error())
}

func TestUsers_GrantRole_UnknownRole(t *testing.T) {
	svc := &fakeSvc{grantErr: rbacdomain.ErrUnknownGlobalRole}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/alice/grant-role", "galactic-emperor"))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `Unknown global role: galactic-emperor`)
}

func TestUsers_GrantRole_UserNotFound(t *testing.T) {
	svc := &fakeSvc{grantErr: rbacdomain.ErrUserNotFound}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/nobody/grant-role", "admin"))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"user not found"`)
}

func TestUsers_RevokeRole_Happy(t *testing.T) {
	svc := &fakeSvc{}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	w := httptest.NewRecorder()
	r.ServeHTTP(w, postRoleRequest("/ui/v1/rbac/users/alice/revoke-role", "admin"))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"Role has been revoked"`)
	assert.Equal(t, "alice", svc.revokedUser)
	assert.Equal(t, "admin", svc.revokedRole)
}

func TestGroupMembers_Paged(t *testing.T) {
	svc := &fakeSvc{members: []rbacdomain.GroupMember{{ID: 4, Username: "bob", IsActive: true}}}
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}
	r := newEngine(t, svc, lookup, 42, true)

	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups/grp-9/members?q=bo&limit=5", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"items":[{"username":"bob"`)
	assert.Equal(t, "grp-9", svc.membersGroup)
	assert.Equal(t, rbacdomain.ListQuery{Search: "bo", Page: listing.Page{Limit: 5}}, svc.lastQuery)
}

func TestGroupMembers_ForbiddenAndNotFound(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}

	r := newEngine(t, &fakeSvc{}, lookup, 42, false)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups/grp-9/members", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.NotContains(t, w.Body.String(), `"items"`)

	r = newEngine(t, &fakeSvc{groupNotFound: true}, lookup, 42, true)
	req = httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/groups/grp-9/members", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "group not found")
}

func TestUsers_ExcludeGroup(t *testing.T) {
	lookup := &fakeLookup{users: map[int64]store.User{42: {ID: 42}}}

	svc := &fakeSvc{}
	r := newEngine(t, svc, lookup, 42, true)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/users?exclude_group=dev", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, "dev", svc.lastExclude)

	open := &fakeSvc{}
	r = newEngine(t, open, lookup, 42, false)
	req = httptest.NewRequest(http.MethodGet, "/ui/v1/rbac/simple-users?exclude_group=dev", nil)
	w = httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Zero(t, open.lastExclude, "the open list must not filter by membership")
}

func (f *fakeSvc) UpdateGroup(ctx context.Context, u model.Principal, slug string, in rbacdomain.UpdateGroupInput) (rbacdomain.Group, rbacdomain.FieldErrors, error) {
	name := ""
	if in.Name != nil {
		name = *in.Name
	}
	return f.UpdateGroupName(ctx, u, slug, name, in.Etag)
}
