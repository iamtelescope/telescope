package connections_test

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
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	connshandler "github.com/iamtelescope/telescope/internal/web/handlers/connections"
)

type fakeSvc struct {
	page            listing.Result[connsdomain.Connection]
	pageQuery       connsdomain.ListQuery
	pageErr         error
	roleBindings    []connsdomain.RoleBinding
	one             connsdomain.Connection
	createOut       string
	updateOut       string
	deleteSrcCount  int
	createErr       error
	updateErr       error
	deleteErr       error
	getErr          error
	bindingsErr     error
	grantChanged    bool
	grantErr        error
	revokeChanged   bool
	revokeErr       error
	createFieldErrs connsdomain.FieldErrors
	updateFieldErrs connsdomain.FieldErrors
	grantFieldErrs  connsdomain.FieldErrors
	revokeFieldErrs connsdomain.FieldErrors
	updateRetarget  connsdomain.Retarget
}

func (f *fakeSvc) ListPage(_ context.Context, _ model.Principal, q connsdomain.ListQuery) (listing.Result[connsdomain.Connection], error) {
	f.pageQuery = q
	return f.page, f.pageErr
}
func (f *fakeSvc) Get(context.Context, model.Principal, string) (connsdomain.Connection, error) {
	return f.one, f.getErr
}
func (f *fakeSvc) Create(context.Context, model.Principal, connsdomain.Input) (connsdomain.Connection, connsdomain.FieldErrors, error) {
	return connsdomain.Connection{Slug: f.createOut}, f.createFieldErrs, f.createErr
}
func (f *fakeSvc) Update(_ context.Context, _ model.Principal, _ string, _ connsdomain.Input, _ patch.Mask, rt connsdomain.Retarget) (connsdomain.Connection, connsdomain.FieldErrors, error) {
	f.updateRetarget = rt
	return connsdomain.Connection{Slug: f.updateOut}, f.updateFieldErrs, f.updateErr
}
func (f *fakeSvc) Delete(context.Context, model.Principal, string, string) (int, error) {
	return f.deleteSrcCount, f.deleteErr
}
func (f *fakeSvc) GrantableRoles(context.Context, model.Principal, string) ([]rbac.GrantableRole, error) {
	return nil, nil
}

func (f *fakeSvc) ListRoleBindings(context.Context, model.Principal, string, connsdomain.RoleBindingQuery) (listing.Result[connsdomain.RoleBinding], error) {
	if f.bindingsErr != nil {
		return listing.Result[connsdomain.RoleBinding]{}, f.bindingsErr
	}
	return listing.Result[connsdomain.RoleBinding]{Items: f.roleBindings, Total: len(f.roleBindings)}, nil
}
func (f *fakeSvc) GrantRole(context.Context, model.Principal, string, connsdomain.RoleMutationInput) (connsdomain.RoleBinding, bool, connsdomain.FieldErrors, error) {
	return connsdomain.RoleBinding{}, f.grantChanged, f.grantFieldErrs, f.grantErr
}
func (f *fakeSvc) SetRoleManager(context.Context, model.Principal, string, connsdomain.RoleMutationInput, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetRoleBindingManager(context.Context, model.Principal, string, string, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetRoleBindings(context.Context, model.Principal, string, rolebinding.SetInput) (rolebinding.SetResult, connsdomain.FieldErrors, error) {
	return rolebinding.SetResult{}, nil, nil
}
func (f *fakeSvc) RoleBindingRevision(context.Context, model.Principal, string) (string, error) {
	return "", nil
}
func (f *fakeSvc) RevokeRole(context.Context, model.Principal, string, connsdomain.RoleMutationInput) (bool, connsdomain.FieldErrors, error) {
	return f.revokeChanged, f.revokeFieldErrs, f.revokeErr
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
		if id > 0 {
			ctx := common.WithUserInfo(c.Request.Context(),
				&common.UserInfo{ID: id, Username: "test"})
			c.Request = c.Request.WithContext(ctx)
		}
		c.Next()
	}
}

type fakeTester struct {
	data        datasources.TestConnectionResult
	fieldErrs   datasources.FieldErrors
	err         error
	called      bool
	sawCaller   model.Principal
	sawInput    servicesdomain.ConnectionOverrides
	sawRetarget connsdomain.Retarget
	sawTarget   servicesdomain.ContextTarget
	sawContext  string
}

func (f *fakeTester) ListContexts(_ context.Context, caller model.Principal, target servicesdomain.ContextTarget) (datasources.ContextList, datasources.FieldErrors, error) {
	f.called = true
	f.sawCaller = caller
	f.sawTarget = target
	return datasources.ContextList{Contexts: []datasources.ListedContext{
		{MatchedContext: datasources.MatchedContext{Name: "lab"}, Matched: true},
	}}, f.fieldErrs, f.err
}

func (f *fakeTester) TestContext(_ context.Context, caller model.Principal, target servicesdomain.ContextTarget, name string) (datasources.ContextTestResult, datasources.FieldErrors, error) {
	f.called = true
	f.sawCaller = caller
	f.sawTarget = target
	f.sawContext = name
	return datasources.ContextTestResult{Error: "no route"}, f.fieldErrs, f.err
}

func (f *fakeTester) TestExistingConnection(_ context.Context, caller model.Principal, _ string, in servicesdomain.ConnectionOverrides, rt connsdomain.Retarget) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	f.called = true
	f.sawCaller = caller
	f.sawInput = in
	f.sawRetarget = rt
	return f.data, f.fieldErrs, f.err
}

func newEngine(svc connsdomain.Service, lookup *fakeLookup, userID int64) *gin.Engine {
	return newEngineWithTester(svc, lookup, userID, &fakeTester{})
}

func newEngineWithTester(svc connsdomain.Service, _ *fakeLookup, userID int64, tester connshandler.ConnectionTester) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(asUser(userID))
	h := connshandler.NewHandler(svc, tester)
	h.RegisterRoutes(r)
	return r
}

func TestPostTest_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 0)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestPostTest_InsufficientPermissions(t *testing.T) {
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7,
		&fakeTester{err: servicesdomain.ErrInsufficientPermissions})
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestPostTest_ConnectionNotFound(t *testing.T) {
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7,
		&fakeTester{err: servicesdomain.ErrConnectionNotFound})
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestPostTest_HappyPath(t *testing.T) {
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7,
		&fakeTester{data: datasources.TestConnectionResult{Result: true}})
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"result":true`)
}

func TestPostTest_ForwardsOverrideBody(t *testing.T) {
	tester := &fakeTester{data: datasources.TestConnectionResult{Result: true}}
	r := newEngineWithTester(&fakeSvc{one: connsdomain.Connection{Kind: "clickhouse"}}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test",
		strings.NewReader(`{"data":{"host":"typed-host"},"secrets":{"password":"typed"}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.True(t, tester.called)
	require.IsType(t, &connsdomain.ClickhouseData{}, tester.sawInput.Data,
		"the override is read as the stored connection's kind")
	assert.Equal(t, "typed-host", tester.sawInput.Data.(*connsdomain.ClickhouseData).Host,
		"the on-screen configuration must reach the tester")
	require.NotNil(t, tester.sawInput.Secrets["password"])
	assert.Equal(t, "typed", tester.sawInput.Secrets["password"].RevealString(),
		"secret overrides must reach the tester too")
	assert.Equal(t, connsdomain.RetargetIfPermitted, tester.sawRetarget,
		"the web UI lets the caller's retarget permission apply")
}

func TestPostTest_SecretsOnlyOverrideNeedsNoLookup(t *testing.T) {
	tester := &fakeTester{data: datasources.TestConnectionResult{Result: true}}
	r := newEngineWithTester(&fakeSvc{getErr: connsdomain.ErrNotFound}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test",
		strings.NewReader(`{"secrets":{"password":"typed"}}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.True(t, tester.called, "without a data override the kind is not needed")
	assert.Nil(t, tester.sawInput.Data)
}

func TestPostTest_DataOverrideOnUnknownConnection(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{getErr: connsdomain.ErrNotFound}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test",
		strings.NewReader(`{"data":{"host":"typed-host"}}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
	assert.False(t, tester.called)
}

func TestPostTest_SecretInDataOverrideIsRejected(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{one: connsdomain.Connection{Kind: "clickhouse"}}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test",
		strings.NewReader(`{"data":{"host":"h","password":"p"}}`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "must be sent in secrets")
	assert.False(t, tester.called)
}

func TestPostTest_InvalidBody(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test",
		strings.NewReader(`not json`))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "invalid request body")
	assert.False(t, tester.called,
		"a body the transport cannot parse must never reach the domain")
}

func TestPostTest_DataSourceError_IsSanitized(t *testing.T) {
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7,
		&fakeTester{err: &servicesdomain.DataSourceError{
			Err: errors.New("dial ch:9440: password=hunter2 rejected"),
		}})
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "connection test failed")
	assert.NotContains(t, w.Body.String(), "hunter2",
		"a saved-connection test must not echo credentials the caller cannot read")
}

func TestPostTest_SecretResolutionFailure_IsGeneric(t *testing.T) {
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7,
		&fakeTester{err: connsdomain.ErrSecretsUnavailable})
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "internal server error")
	assert.NotContains(t, w.Body.String(), "secrets are unavailable")
}

func activeLookup(id int64) *fakeLookup {
	return &fakeLookup{users: map[int64]store.User{
		id: {ID: id, IsActive: true},
	}}
}

func TestNoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 0)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestUIList_Paged(t *testing.T) {
	svc := &fakeSvc{page: listing.Result[connsdomain.Connection]{
		Items: []connsdomain.Connection{{ID: 1, Kind: "clickhouse", Slug: "c1", Name: "C1", Permissions: []string{}}},
		Total: 12,
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/connections?limit=5&offset=10&q=prod&sort=updated_at&order=desc&access=use&kind=clickhouse", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Items []map[string]any `json:"items"`
			Total int              `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	require.True(t, env.Result)
	assert.Equal(t, 12, env.Data.Total)
	require.Len(t, env.Data.Items, 1)
	assert.Equal(t, "c1", env.Data.Items[0]["slug"])
	assert.Equal(t, connsdomain.ListQuery{
		Search: "prod",
		Access: connsdomain.ListAccessUse,
		Kind:   "clickhouse",
		Sort:   listing.Sort{Key: "updated_at", Desc: true},
		Page:   listing.Page{Limit: 5, Offset: 10},
	}, svc.pageQuery)
}

func TestUIList_InvalidParams(t *testing.T) {
	for query, svcErr := range map[string]error{
		"offset=x":  nil,
		"kind=nope": listing.Invalid("kind", "unknown value %q", "nope"),
	} {
		r := newEngine(&fakeSvc{pageErr: svcErr}, activeLookup(7), 7)
		req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections?"+query, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, query)
		assert.Contains(t, w.Body.String(), `"result":false`, query)
		assert.Contains(t, w.Body.String(), "invalid ", query)
	}
}

func TestUIList_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{pageErr: errors.New("kaboom")}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), "internal server error")
}

func TestGetOne_NotFound(t *testing.T) {
	svc := &fakeSvc{getErr: connsdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections/9", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestGetOne_HappyPath(t *testing.T) {
	svc := &fakeSvc{one: connsdomain.Connection{ID: 9, Slug: "cn", Name: "cn", Permissions: []string{}}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections/9", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"slug":"cn"`)
	assert.NotContains(t, w.Body.String(), `"id"`, "database keys stay inside the server")
}

func TestCreate_HappyPath(t *testing.T) {
	svc := &fakeSvc{createOut: "clickhouse-prod"}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections",
		strings.NewReader(`{"kind":"clickhouse","slug":"clickhouse-prod","name":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"slug":"clickhouse-prod"`)
}

func TestCreate_BadJSON(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections",
		strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestCreate_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{createErr: connsdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestCreate_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{createFieldErrs: connsdomain.FieldErrors{"name": "required"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Validation struct {
			Result  bool              `json:"result"`
			Columns map[string]string `json:"columns"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "required", env.Validation.Columns["name"])
}

func TestUpdate_NotFound(t *testing.T) {
	svc := &fakeSvc{updateErr: connsdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/connections/9",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestUpdate_LetsRetargetApply(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/connections/9",
		strings.NewReader(`{"kind":"clickhouse","name":"n","data":{"host":"h"}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, connsdomain.RetargetIfPermitted, svc.updateRetarget,
		"the web UI lets the caller's retarget permission apply")
}

func TestUpdate_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{updateErr: connsdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/connections/9",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestDelete_HappyPath(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/connections/9", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection deleted")
}

func TestDelete_InUse_ReportsSourceCount(t *testing.T) {
	svc := &fakeSvc{deleteErr: connsdomain.ErrInUse, deleteSrcCount: 3}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/connections/9", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection in use by 3 source(s)")
}

func TestDelete_NotFound(t *testing.T) {
	svc := &fakeSvc{deleteErr: connsdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/connections/9", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestRoleBindings_NotFound(t *testing.T) {
	svc := &fakeSvc{bindingsErr: connsdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/connections/9/role-bindings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestGrant_RoleHasBeenGranted(t *testing.T) {
	svc := &fakeSvc{grantChanged: true}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/grant-role",
		strings.NewReader(`{"subject":{"kind":"user","name":"alice"},"role":"tlsc-editor"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "Role has been granted")
}

func TestGrant_AlreadyExists(t *testing.T) {
	svc := &fakeSvc{grantChanged: false}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/grant-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "Grant already exist")
}

func TestRevoke_HasBeenRevoked(t *testing.T) {
	svc := &fakeSvc{revokeChanged: true}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/revoke-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "Grant has been revoked")
}

func TestRevoke_DoesNotExist(t *testing.T) {
	svc := &fakeSvc{revokeChanged: false}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/revoke-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "Grant does not exist")
}

func TestGrant_ConnectionNotFound(t *testing.T) {
	svc := &fakeSvc{grantErr: connsdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/grant-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found")
}

func TestGrant_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{grantFieldErrs: connsdomain.FieldErrors{"role": "unknown role"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/connections/9/grant-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Validation struct {
			Result  bool              `json:"result"`
			Columns map[string]string `json:"columns"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "unknown role", env.Validation.Columns["role"])
}

func TestPostTest_IdentityComesFromTheAuthenticatedCaller(t *testing.T) {
	tester := &fakeTester{data: datasources.TestConnectionResult{Result: true}}
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7, tester)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/connections/9/test", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.True(t, tester.called)
	assert.Equal(t, int64(7), tester.sawCaller.ID)
	assert.Equal(t, "test", tester.sawCaller.Username)
}

func postJSON(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
	return w
}

func TestContexts_SavedConnectionIsAddressedBySlug(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{one: connsdomain.Connection{Kind: "kubernetes"}}, activeLookup(7), 7, tester)

	w := postJSON(r, "/ui/v1/connections/k8s/contexts", `{"data":{"auth_mode":"kubeconfig","context_filter":"name = \"lab\""}}`)
	assert.Contains(t, w.Body.String(), `"name":"lab"`)
	assert.Contains(t, w.Body.String(), `"matched":true`)
	assert.Equal(t, "k8s", tester.sawTarget.Connection)
	assert.NotNil(t, tester.sawTarget.Overrides.Data)

	w = postJSON(r, "/ui/v1/connections/k8s/test-context", `{"context":"lab"}`)
	assert.Contains(t, w.Body.String(), "no route")
	assert.Equal(t, "lab", tester.sawContext)
	assert.Nil(t, tester.sawTarget.Overrides.Data)
}

func TestContexts_NewConnectionIsAddressedByKind(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7, tester)
	body := `{"data":{"auth_mode":"kubeconfig"},"secrets":{"kubeconfig":"typed"},"context":"lab"}`

	postJSON(r, "/ui/v1/services/list-contexts/kubernetes", body)
	assert.Empty(t, tester.sawTarget.Connection)
	assert.Equal(t, "kubernetes", tester.sawTarget.Kind)
	assert.Contains(t, tester.sawTarget.Overrides.Secrets, "kubeconfig")

	postJSON(r, "/ui/v1/services/test-context/kubernetes", body)
	assert.Equal(t, "lab", tester.sawContext)
}

func TestContexts_Refusals(t *testing.T) {
	tester := &fakeTester{}
	r := newEngineWithTester(&fakeSvc{}, activeLookup(7), 7, tester)
	w := postJSON(r, "/ui/v1/connections/k8s/test-context", `{}`)
	assert.Contains(t, w.Body.String(), "This field is required.")
	assert.False(t, tester.called)

	tester.err = servicesdomain.ErrInsufficientPermissions
	w = postJSON(r, "/ui/v1/connections/k8s/contexts", "")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "insufficient permissions")

	w = postJSON(newEngineWithTester(&fakeSvc{}, activeLookup(7), 0, tester), "/ui/v1/connections/k8s/contexts", "")
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}
