package services_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	serviceshandler "github.com/iamtelescope/telescope/internal/web/handlers/services"
)

type fakeDS struct {
	testConnRes  datasources.TestConnectionResult
	testConnFErr datasources.FieldErrors
	testConnErr  error
	schemaOut    []datasources.SchemaColumn
	schemaFE     datasources.FieldErrors
	schemaErr    error

	schemaBody []byte
}

func (f *fakeDS) TestConnection(_ context.Context, _ json.RawMessage) (datasources.TestConnectionResult, datasources.FieldErrors, error) {
	return f.testConnRes, f.testConnFErr, f.testConnErr
}
func (f *fakeDS) GetSchema(_ context.Context, _ json.RawMessage, body json.RawMessage) ([]datasources.SchemaColumn, datasources.FieldErrors, error) {
	f.schemaBody = append([]byte(nil), body...)
	return f.schemaOut, f.schemaFE, f.schemaErr
}
func (f *fakeDS) FetchData(context.Context, datasources.SourceContext, json.RawMessage, datasources.ReadInput) (datasources.ReadResult, datasources.FieldErrors, error) {
	return datasources.ReadResult{}, nil, nil
}
func (f *fakeDS) FetchGraphData(context.Context, datasources.SourceContext, json.RawMessage, datasources.ReadInput) (datasources.Histogram, datasources.FieldErrors, error) {
	return datasources.Histogram{}, nil, nil
}
func (f *fakeDS) FetchFacets(context.Context, datasources.SourceContext, json.RawMessage, datasources.ReadInput) (datasources.Facets, datasources.FieldErrors, error) {
	return datasources.Facets{}, nil, nil
}
func (f *fakeDS) GetAllContextColumnsData(context.Context, datasources.SourceContext, json.RawMessage) (map[string]any, error) {
	return nil, nil
}
func (f *fakeDS) Autocomplete(context.Context, datasources.SourceContext, json.RawMessage, json.RawMessage) (datasources.AutocompleteResult, datasources.FieldErrors, error) {
	return datasources.AutocompleteResult{}, nil, nil
}
func (f *fakeDS) DiscoverJSONKeys(context.Context, datasources.SourceContext, json.RawMessage, json.RawMessage) (datasources.JSONKeysResult, datasources.FieldErrors, error) {
	return datasources.JSONKeysResult{}, nil, nil
}
func (f *fakeDS) FetchDataAndGraph(context.Context, datasources.SourceContext, json.RawMessage, datasources.ReadInput) (datasources.DataAndGraph, datasources.FieldErrors, error) {
	return datasources.DataAndGraph{}, nil, nil
}
func (f *fakeDS) GetContextColumnData(context.Context, datasources.SourceContext, json.RawMessage, json.RawMessage) (any, datasources.FieldErrors, error) {
	return nil, nil, nil
}

type fakeStore struct {
	conn        store.Connection
	connErr     error
	rbacBinds   []store.ConnectionRoleBinding
	rbacBindErr error
	rbacGroups  []int64
	admin       bool
}

func (f *fakeStore) GetConnection(_ context.Context, _ int64) (store.Connection, error) {
	return f.conn, f.connErr
}
func (f *fakeStore) GetConnectionBySlug(_ context.Context, _ string) (store.Connection, error) {
	return f.conn, f.connErr
}
func (f *fakeStore) ListConnectionRoleBindingsByConnection(_ context.Context, _ int64) ([]store.ConnectionRoleBinding, error) {
	return f.rbacBinds, f.rbacBindErr
}
func (f *fakeStore) ListUserGroupIDs(_ context.Context, _ int64) ([]int64, error) {
	return f.rbacGroups, nil
}
func (f *fakeStore) ListGlobalRoleBindings(_ context.Context) ([]store.GlobalRoleBinding, error) {
	return nil, nil
}
func (f *fakeStore) ListGlobalRoleBindingsForSubject(_ context.Context, userID int64, _ []int64) ([]store.GlobalRoleBinding, error) {
	if !f.admin {
		return nil, nil
	}
	return []store.GlobalRoleBinding{{ID: 1, UserID: &userID, Role: rbac.RoleGlobalAdmin}}, nil
}

func (f *fakeStore) ListRolesOfKind(context.Context, string) ([]store.Role, error) {
	return nil, nil
}

func (f *fakeStore) GetMaxConcurrentQueries(context.Context, int64, *int64) (*int, error) {
	return nil, nil
}

func (f *fakeStore) CountRunningQueries(context.Context, int64, *int64) (int, error) {
	return 0, nil
}

func (f *fakeStore) WithTx(context.Context, func(tx store.Store) error) error {
	return errors.New("fakeStore has no transactions")
}

type fakeSecretResolver struct{}

func (f *fakeSecretResolver) ResolveSecrets(_ context.Context, conn store.Connection) (json.RawMessage, error) {
	return conn.Data, nil
}

func (f *fakeSecretResolver) ResolveSecretsWithOverrides(_ context.Context, conn store.Connection, _ connsdomain.Data, _ connsdomain.SecretInput, _ bool) (json.RawMessage, *connsdomain.Retargeted, datasources.FieldErrors, error) {
	return conn.Data, nil, nil, nil
}

var registerMu sync.Mutex
var nextID int

func registerFakeDS(t *testing.T, ds datasources.DataSource) string {
	t.Helper()
	registerMu.Lock()
	defer registerMu.Unlock()
	nextID++
	kind := "fake-test-ds-" + intToStr(nextID)
	datasources.Register(kind, ds)
	return kind
}

func intToStr(i int) string {
	if i == 0 {
		return "0"
	}
	out := ""
	for i > 0 {
		out = string(rune('0'+i%10)) + out
		i /= 10
	}
	return out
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

func newEngine(s *fakeStore, userID int64, isAdmin bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	s.admin = isAdmin
	r := gin.New()
	r.Use(asUser(userID))
	h := serviceshandler.NewHandler(servicesdomain.NewService(s, &fakeSecretResolver{}, testutil.AuditRecorder()))
	h.RegisterRoutes(r)
	return r
}

func TestTestConnection_UnsupportedKind(t *testing.T) {
	r := newEngine(&fakeStore{}, 7, true)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/no-such-kind",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "Unsupported source kind: no-such-kind")
}

func TestTestConnection_HappyPath_PassesBodyThrough(t *testing.T) {
	ds := &fakeDS{testConnRes: datasources.TestConnectionResult{Result: true}}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 7, true)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/"+kind,
		strings.NewReader(`{"host":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Data struct {
			Result bool `json:"result"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.True(t, env.Data.Result)
}

func TestTestConnection_FieldErrors_MarkInvalid(t *testing.T) {
	ds := &fakeDS{testConnFErr: datasources.FieldErrors{"host": "required"}}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 7, true)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/"+kind,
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
	assert.Equal(t, "required", env.Validation.Columns["host"])
}

func TestTestConnection_DataSourceError_SurfacedVisibly(t *testing.T) {
	ds := &fakeDS{testConnErr: errors.New("dial tcp: connection refused")}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 7, true)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/"+kind, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), "dial tcp: connection refused")
}

func TestTestConnection_NonAdminWithoutCreatePerm_Forbidden(t *testing.T) {
	ds := &fakeDS{testConnRes: datasources.TestConnectionResult{Result: true}}
	kind := registerFakeDS(t, ds)

	r := newEngine(&fakeStore{}, 7, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/"+kind, strings.NewReader(`{"host":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestTestConnection_NoUserInfo_401(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 0, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/test-connection/"+kind, strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestGetSourceSchema_MissingConnectionID_MarkInvalid(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 7, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind,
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
	assert.Equal(t, "This field is required.", env.Validation.Columns["connection"])
}

func TestGetSourceSchema_ConnectionNotFound(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{connErr: store.ErrNotFound}, 7, true)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind,
		strings.NewReader(`{"connection":"c42"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found or you have no permission to read it")
}

func TestGetSourceSchema_HappyPath_AdminAndForwardsBody(t *testing.T) {
	cols := []datasources.SchemaColumn{{Name: "ts", Type: "DateTime64(3)"}}
	ds := &fakeDS{schemaOut: cols}
	kind := registerFakeDS(t, ds)
	r := newEngine(
		&fakeStore{conn: store.Connection{ID: 42, Kind: kind, Data: []byte(`{"host":"h"}`)}},
		7, true,
	)
	body := `{"connection":"c42","database":"d","table":"t"}`
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"name":"ts"`)
	assert.JSONEq(t, body, string(ds.schemaBody),
		"the FULL body must be forwarded to GetSchema, not just the peek")
}

func TestGetSourceSchema_HiddenConnectionLooksMissing(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)

	r := newEngine(&fakeStore{conn: store.Connection{ID: 42, Kind: kind}}, 7, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind,
		strings.NewReader(`{"connection":"c42"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "connection not found or you have no permission to read it",
		"a connection the caller cannot read looks like one that does not exist")
}

func TestGetSourceSchema_NoUserInfo_401(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 0, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind,
		strings.NewReader(`{"connection":"c1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestGetSourceSchema_BadJSON_FailedMessage(t *testing.T) {
	ds := &fakeDS{}
	kind := registerFakeDS(t, ds)
	r := newEngine(&fakeStore{}, 7, false)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/services/get-source-schema/"+kind,
		strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "invalid request body")
}
