package users_test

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
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

type fakeSvc struct {
	users map[int64]model.User
	err   error

	createResult usersdomain.CreateInvitedResult
	createErrs   usersdomain.FieldErrors
	createErr    error
	createCalled bool

	setActiveErr    error
	setActiveCalled bool
	setActiveUser   string
	setActiveValue  bool

	regenResult usersdomain.RegenerateInviteResult
	regenErr    error
	regenCalled bool
	regenTarget string
}

func (f *fakeSvc) GetByID(_ context.Context, id int64) (model.User, error) {
	if f.err != nil {
		return model.User{}, f.err
	}
	u, ok := f.users[id]
	if !ok {
		return model.User{}, store.ErrNotFound
	}
	return u, nil
}

func (f *fakeSvc) CreateInvited(_ context.Context, _ model.Principal, _ usersdomain.CreateInvitedInput) (usersdomain.CreateInvitedResult, usersdomain.FieldErrors, error) {
	f.createCalled = true
	return f.createResult, f.createErrs, f.createErr
}

func (f *fakeSvc) Reach(context.Context, model.Principal) (rbac.Reach, error) {
	return rbac.Reach{}, nil
}

func (f *fakeSvc) WhoAmI(_ context.Context, caller model.Principal) (usersdomain.Identity, error) {
	return usersdomain.Identity{Username: caller.Username}, nil
}

func (f *fakeSvc) SetActive(_ context.Context, _ model.Principal, username string, isActive bool, _ string) (rbacdomain.UserAccess, error) {
	f.setActiveCalled = true
	f.setActiveUser = username
	f.setActiveValue = isActive
	return rbacdomain.UserAccess{}, f.setActiveErr
}

func (f *fakeSvc) RegenerateInvite(_ context.Context, _ model.Principal, username, _ string) (usersdomain.RegenerateInviteResult, error) {
	f.regenCalled = true
	f.regenTarget = username
	return f.regenResult, f.regenErr
}

func asUser(id int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if id > 0 {
			ctx := common.WithUserInfo(c.Request.Context(),
				&common.UserInfo{ID: id, Username: "test"})
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}

type fakeGlobalStore struct {
	admin  bool
	groups []store.GroupRef
}

func (f fakeGlobalStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, _ []int64) ([]store.GlobalRoleBinding, error) {
	if !f.admin {
		return nil, nil
	}
	return []store.GlobalRoleBinding{{ID: 1, UserID: &userID, Role: rbac.RoleGlobalAdmin}}, nil
}

func (f fakeGlobalStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}
func (fakeGlobalStore) ListUserGroupIDs(context.Context, int64) ([]int64, error) { return nil, nil }

func (f fakeGlobalStore) GetUserWithGroupsByID(_ context.Context, id int64) (store.UserWithGroups, error) {
	return store.UserWithGroups{User: store.User{ID: id}, Groups: f.groups}, nil
}

func newEngine(svc usersdomain.Service, userID int64, admin bool, groups ...store.GroupRef) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.UseRawPath = true
	r.Use(asUser(userID))
	h := usershandler.NewHandler(svc, fakeGlobalStore{admin: admin, groups: groups})
	h.RegisterRoutes(r)
	return r
}

func TestWhoami_HappyPath_AdminEmitsPermissionSet(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{
		7: {ID: 7, Username: "alice", FirstName: "Alice", LastName: "Andersen", Provider: "local",
			AvatarURL: "https://x/y.png"},
	}}
	r := newEngine(svc, 7, true)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.Contains(t, body, `"first_name":"Alice"`)
	assert.Contains(t, body, `"last_name":"Andersen"`)
	assert.Contains(t, body, `"type":"local"`)
	assert.Contains(t, body, `"avatar_url":"https://x/y.png"`)

	assert.Contains(t, body, "global_read_user",
		"admin whoami must include the admin global permission set")
}

func TestWhoami_NonAdmin_HoldsOnlyTheOwnPermissions(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{
		7: {ID: 7, Username: "bob"},
	}}
	r := newEngine(svc, 7, false)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()

	assert.Contains(t, body, `"permissions":["manage_own_saved_views","manage_own_tokens","view_own_history"]`,
		"a person without roles holds the own permissions only")
	assert.Contains(t, body, `"groups":[]`,
		"empty group slice must marshal as [] so the SPA can map over it")
}

func TestWhoami_EmitsGroupMemberships(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{
		7: {ID: 7, Username: "bob"},
	}}
	r := newEngine(svc, 7, false,
		store.GroupRef{ID: 3, Slug: "dev", Name: "dev"}, store.GroupRef{ID: 4, Slug: "oncall", Name: "oncall"})
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"groups":[{"slug":"dev","name":"dev"},{"slug":"oncall","name":"oncall"}]`)
}

func TestWhoami_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0, false)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestWhoami_SessionUserGone_401(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{}}
	r := newEngine(svc, 7, false)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "session user not found")
}

func TestWhoami_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{err: errors.New("boom")}
	r := newEngine(svc, 7, false)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/whoami", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), "internal server error")
}

func postCreateUserRequest(t *testing.T, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/rbac/users", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestCreateUser_HappyPath_WireShape(t *testing.T) {
	svc := &fakeSvc{
		users: map[int64]model.User{7: {ID: 7, Username: "admin"}},
		createResult: usersdomain.CreateInvitedResult{
			User: rbacdomain.UserAccess{ID: 42, Username: "carol", FirstName: "Carol", LastName: "Danvers"},
			Code: "the-raw-invite-code",
		},
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postCreateUserRequest(t, `{"username":"carol","first_name":"Carol","last_name":"Danvers"}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, svc.createCalled)

	var env struct {
		Data struct {
			Username   string `json:"username"`
			FirstName  string `json:"first_name"`
			LastName   string `json:"last_name"`
			InviteCode string `json:"invite_code"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, "carol", env.Data.Username)
	assert.Equal(t, "Carol", env.Data.FirstName)
	assert.Equal(t, "Danvers", env.Data.LastName)
	assert.Equal(t, "the-raw-invite-code", env.Data.InviteCode)
}

func TestCreateUser_NonAdminCaller_Forbidden(t *testing.T) {
	svc := &fakeSvc{
		users:     map[int64]model.User{7: {ID: 7, Username: "bob"}},
		createErr: usersdomain.ErrForbidden,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postCreateUserRequest(t, `{"username":"carol"}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestCreateUser_ValidationError_MarksInvalid(t *testing.T) {
	svc := &fakeSvc{
		users:      map[int64]model.User{7: {ID: 7, Username: "admin"}},
		createErrs: usersdomain.FieldErrors{"username": "username is required"},
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postCreateUserRequest(t, `{"username":""}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"username":"username is required"`)
}

func TestCreateUser_InvalidJSON_200WithErrors(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{7: {ID: 7, Username: "admin"}}}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postCreateUserRequest(t, `not json`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.False(t, svc.createCalled, "the service must not be called with a body that didn't even parse")
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestCreateUser_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postCreateUserRequest(t, `{"username":"carol"}`))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func postJSONRequest(t *testing.T, path, body string) *http.Request {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return req
}

func TestSetUserActive_HappyPath(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{7: {ID: 7, Username: "admin"}}}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"result":true`)
	assert.True(t, svc.setActiveCalled)
	assert.Equal(t, "dana", svc.setActiveUser)
	assert.False(t, svc.setActiveValue)
}

func TestSetUserActive_Forbidden(t *testing.T) {
	svc := &fakeSvc{
		users:        map[int64]model.User{7: {ID: 7, Username: "bob"}},
		setActiveErr: usersdomain.ErrForbidden,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestSetUserActive_NotCoveredNamesTheReason(t *testing.T) {
	refusal := &rbac.BindingsNotCoveredError{
		Shown:  []rbac.Gap{{Kind: rbac.RoleKindSource, Object: "nginx", Role: rbac.RoleSourceRawQueryUser, Missing: []string{rbac.PermSourceRawQuery}}},
		Hidden: []rbac.Gap{{Kind: rbac.RoleKindSource, Object: "secret", Role: rbac.RoleSourceViewer, Missing: []string{rbac.PermSourceRead}}},
	}
	svc := &fakeSvc{
		users:        map[int64]model.User{7: {ID: 7, Username: "bob"}},
		setActiveErr: refusal,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"result":false`)
	assert.Contains(t, body, "role tlsc-raw-query-user on source nginx needs raw_query")
	assert.NotContains(t, body, "secret", "a hidden object stays hidden")
}

func TestSetUserActive_CannotActOnSelf(t *testing.T) {
	svc := &fakeSvc{
		users:        map[int64]model.User{7: {ID: 7, Username: "admin"}},
		setActiveErr: usersdomain.ErrCannotActOnSelf,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/admin/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "cannot perform this action on your own account")
}

func TestSetUserActive_TargetNotFound(t *testing.T) {
	svc := &fakeSvc{
		users:        map[int64]model.User{7: {ID: 7, Username: "admin"}},
		setActiveErr: usersdomain.ErrNotFound,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/nobody/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "user not found")
}

func TestSetUserActive_UsernameIsUnescapedFromThePath(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{7: {ID: 7, Username: "admin"}}}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/ops%2Fbot@example.com/set-active", `{"is_active":false}`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, svc.setActiveCalled)
	assert.Equal(t, "ops/bot@example.com", svc.setActiveUser,
		"a username may hold any character; the path carries it escaped")
}

func TestSetUserActive_InvalidJSON(t *testing.T) {
	svc := &fakeSvc{users: map[int64]model.User{7: {ID: 7, Username: "admin"}}}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/set-active", `not json`))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.False(t, svc.setActiveCalled)
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestSetUserActive_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/set-active", `{"is_active":false}`))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestRegenerateInvite_HappyPath_WireShape(t *testing.T) {
	svc := &fakeSvc{
		users:       map[int64]model.User{7: {ID: 7, Username: "admin"}},
		regenResult: usersdomain.RegenerateInviteResult{Code: "the-fresh-code"},
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/regenerate-invite", ``))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, svc.regenCalled)
	assert.Equal(t, "dana", svc.regenTarget)

	var env struct {
		Data struct {
			InviteCode string `json:"invite_code"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, "the-fresh-code", env.Data.InviteCode)
}

func TestRegenerateInvite_NotLocalUser(t *testing.T) {
	svc := &fakeSvc{
		users:    map[int64]model.User{7: {ID: 7, Username: "admin"}},
		regenErr: usersdomain.ErrNotLocalUser,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/regenerate-invite", ``))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "only local users can be issued an invite code")
}

func TestRegenerateInvite_Forbidden(t *testing.T) {
	svc := &fakeSvc{
		users:    map[int64]model.User{7: {ID: 7, Username: "bob"}},
		regenErr: usersdomain.ErrForbidden,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/regenerate-invite", ``))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestRegenerateInvite_CannotActOnSelf(t *testing.T) {
	svc := &fakeSvc{
		users:    map[int64]model.User{7: {ID: 7, Username: "admin"}},
		regenErr: usersdomain.ErrCannotActOnSelf,
	}
	r := newEngine(svc, 7, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/admin/regenerate-invite", ``))

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "cannot perform this action on your own account")
}

func TestRegenerateInvite_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0, false)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, postJSONRequest(t, "/ui/v1/rbac/users/dana/regenerate-invite", ``))
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func (f *fakeSvc) SetManager(context.Context, model.Principal, string, string, string) (rbacdomain.UserAccess, usersdomain.FieldErrors, error) {
	return rbacdomain.UserAccess{}, nil, nil
}
