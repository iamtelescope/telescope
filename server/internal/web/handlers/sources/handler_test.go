package sources_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	sourceshandler "github.com/iamtelescope/telescope/internal/web/handlers/sources"
)

type fakeSvc struct {
	page         listing.Result[sourcesdomain.Source]
	pageQuery    sourcesdomain.ListQuery
	pageErr      error
	one          sourcesdomain.Source
	createOut    string
	updateOut    string
	bindings     []sourcesdomain.RoleBinding
	bindingQuery sourcesdomain.RoleBindingQuery
	resolveRow   store.Source
	resolveCon   store.Connection
	resolvePer   []string
	getErr       error
	createErr    error
	updateErr    error
	deleteErr    error
	bindingErr   error
	resolveErr   error
	createFE     sourcesdomain.FieldErrors
	updateFE     sourcesdomain.FieldErrors
	grantChg     bool
	grantFE      sourcesdomain.FieldErrors
	grantErr     error
	revokeChg    bool
	revokeFE     sourcesdomain.FieldErrors
	revokeErr    error

	fetchData      sourcesdomain.ReadResult
	fetchFE        map[string]string
	fetchIn        sourcesdomain.ReadInput
	fetchCalls     int
	fetchInputErrs map[string]string
	fetchErr       error
	graphData      sourcesdomain.Histogram
	graphFE        map[string]string
	graphErr       error
	autoData       any
	autoFE         map[string]string
	autoErr        error
	keysData       any
	keysFE         map[string]string
	keysErr        error
	combData       sourcesdomain.DataAndGraph
	combFE         map[string]string
	combErr        error
	facetsData     datasources.Facets
	facetsIn       sourcesdomain.ReadInput
	facetsFE       map[string]string
	ctxOneData     any
	ctxOneFE       map[string]string
	ctxOneErr      error
	ctxAllData     any
	ctxAllErr      error
}

func (f *fakeSvc) ListPage(_ context.Context, _ model.Principal, q sourcesdomain.ListQuery) (listing.Result[sourcesdomain.Source], error) {
	f.pageQuery = q
	return f.page, f.pageErr
}
func (f *fakeSvc) Get(context.Context, model.Principal, string) (sourcesdomain.Source, error) {
	return f.one, f.getErr
}
func (f *fakeSvc) Create(context.Context, model.Principal, sourcesdomain.Input) (sourcesdomain.Source, sourcesdomain.FieldErrors, error) {
	return sourcesdomain.Source{Slug: f.createOut}, f.createFE, f.createErr
}
func (f *fakeSvc) Update(context.Context, model.Principal, string, sourcesdomain.Input, patch.Mask) (sourcesdomain.Source, sourcesdomain.FieldErrors, error) {
	return sourcesdomain.Source{Slug: f.updateOut}, f.updateFE, f.updateErr
}
func (f *fakeSvc) Delete(context.Context, model.Principal, string, string) error {
	return f.deleteErr
}
func (f *fakeSvc) GrantableRoles(context.Context, model.Principal, string) ([]rbac.GrantableRole, error) {
	return nil, nil
}

func (f *fakeSvc) ListRoleBindings(_ context.Context, _ model.Principal, _ string, q sourcesdomain.RoleBindingQuery) (listing.Result[sourcesdomain.RoleBinding], error) {
	f.bindingQuery = q
	if f.bindingErr != nil {
		return listing.Result[sourcesdomain.RoleBinding]{}, f.bindingErr
	}
	return listing.Result[sourcesdomain.RoleBinding]{Items: f.bindings, Total: len(f.bindings)}, nil
}
func (f *fakeSvc) GrantRole(context.Context, model.Principal, string, sourcesdomain.RoleMutationInput) (sourcesdomain.RoleBinding, bool, sourcesdomain.FieldErrors, error) {
	return sourcesdomain.RoleBinding{}, f.grantChg, f.grantFE, f.grantErr
}
func (f *fakeSvc) SetRoleManager(context.Context, model.Principal, string, sourcesdomain.RoleMutationInput, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetRoleBindingManager(context.Context, model.Principal, string, string, string) (rolebinding.Binding, error) {
	return rolebinding.Binding{}, nil
}

func (f *fakeSvc) SetRoleBindings(context.Context, model.Principal, string, rolebinding.SetInput) (rolebinding.SetResult, sourcesdomain.FieldErrors, error) {
	return rolebinding.SetResult{}, nil, nil
}
func (f *fakeSvc) RoleBindingRevision(context.Context, model.Principal, string) (string, error) {
	return "", nil
}
func (f *fakeSvc) RevokeRole(context.Context, model.Principal, string, sourcesdomain.RoleMutationInput) (bool, sourcesdomain.FieldErrors, error) {
	return f.revokeChg, f.revokeFE, f.revokeErr
}
func (f *fakeSvc) ListScope(context.Context, model.Principal, string, datasources.ScopeListQuery) (datasources.ScopeList, map[string]string, error) {
	return datasources.ScopeList{}, nil, nil
}

func (f *fakeSvc) ListStreams(context.Context, model.Principal, string, datasources.StreamListQuery) (datasources.StreamList, error) {
	return datasources.StreamList{}, nil
}

func (f *fakeSvc) ListContainers(context.Context, model.Principal, string) ([]datasources.Container, error) {
	return nil, nil
}

func (f *fakeSvc) ScopeValues(context.Context, model.Principal, string, sourcesdomain.ScopeValuesRequest) (datasources.DistinctResult, map[string]string, error) {
	return datasources.DistinctResult{}, nil, nil
}

func (f *fakeSvc) ResolveForFetch(context.Context, model.Principal, string) (store.Source, store.Connection, []string, error) {
	return f.resolveRow, f.resolveCon, f.resolvePer, f.resolveErr
}
func (f *fakeSvc) FetchData(_ context.Context, _ model.Principal, _ string, in sourcesdomain.ReadInput, inputErrs map[string]string) (sourcesdomain.ReadResult, map[string]string, error) {
	f.fetchIn = in
	f.fetchInputErrs = inputErrs
	f.fetchCalls++
	if f.fetchFE == nil && len(inputErrs) > 0 {
		return f.fetchData, inputErrs, f.fetchErr
	}
	return f.fetchData, f.fetchFE, f.fetchErr
}
func (f *fakeSvc) FetchGraphData(context.Context, model.Principal, string, sourcesdomain.ReadInput, map[string]string) (sourcesdomain.Histogram, map[string]string, error) {
	return f.graphData, f.graphFE, f.graphErr
}
func (f *fakeSvc) FetchFacets(_ context.Context, _ model.Principal, _ string, in sourcesdomain.ReadInput, _ map[string]string) (datasources.Facets, map[string]string, error) {
	f.facetsIn = in
	return f.facetsData, f.facetsFE, nil
}
func (f *fakeSvc) Autocomplete(context.Context, model.Principal, string, []byte) (any, map[string]string, error) {
	return f.autoData, f.autoFE, f.autoErr
}
func (f *fakeSvc) DiscoverJSONKeys(context.Context, model.Principal, string, []byte) (any, map[string]string, error) {
	return f.keysData, f.keysFE, f.keysErr
}
func (f *fakeSvc) FetchDataAndGraph(context.Context, model.Principal, string, sourcesdomain.ReadInput, map[string]string) (sourcesdomain.DataAndGraph, map[string]string, error) {
	return f.combData, f.combFE, f.combErr
}
func (f *fakeSvc) PrepareTail(context.Context, model.Principal, string, sourcesdomain.TailInput) (*sourcesdomain.Tail, map[string]string, error) {
	return nil, nil, nil
}

func (f *fakeSvc) ReadPage(context.Context, model.Principal, string, sourcesdomain.PageRequest) (sourcesdomain.Page, map[string]string, error) {
	return sourcesdomain.Page{}, nil, nil
}
func (f *fakeSvc) ReadHistogram(context.Context, model.Principal, string, sourcesdomain.HistogramRequest) (sourcesdomain.Histogram, map[string]string, error) {
	return sourcesdomain.Histogram{}, nil, nil
}
func (f *fakeSvc) ReadFacets(context.Context, model.Principal, string, sourcesdomain.FacetsRequest) (datasources.Facets, map[string]string, error) {
	return datasources.Facets{}, nil, nil
}
func (f *fakeSvc) SampleColumn(context.Context, model.Principal, string, sourcesdomain.ColumnSampleRequest) (sourcesdomain.ColumnSample, map[string]string, error) {
	return sourcesdomain.ColumnSample{}, nil, nil
}
func (f *fakeSvc) ValidateQuery(context.Context, model.Principal, string, datasources.QueryCheck) ([]datasources.Diagnostic, error) {
	return nil, nil
}
func (f *fakeSvc) GetContextColumnData(context.Context, model.Principal, string, []byte) (any, map[string]string, error) {
	return f.ctxOneData, f.ctxOneFE, f.ctxOneErr
}
func (f *fakeSvc) GetStatus(context.Context, model.Principal, string) (datasources.Status, error) {
	return datasources.Status{}, f.ctxAllErr
}

func (f *fakeSvc) GetMetadataStatus(context.Context, model.Principal, string) (*datasources.MetadataStatus, error) {
	return nil, f.ctxAllErr
}

func (f *fakeSvc) GetCollectionStatus(context.Context, model.Principal, string) (datasources.CollectionStatus, error) {
	return datasources.CollectionStatus{}, f.ctxAllErr
}

func (f *fakeSvc) ListCollectedPods(context.Context, model.Principal, string, datasources.CollectedPodsQuery) (listing.Result[datasources.CollectedPod], error) {
	return listing.Result[datasources.CollectedPod]{}, f.ctxAllErr
}

func (f *fakeSvc) GetAllContextColumnsData(context.Context, model.Principal, string) (any, error) {
	return f.ctxAllData, f.ctxAllErr
}

type fakeLookup struct {
	users map[int64]store.User
}

func (f *fakeLookup) GetByID(_ context.Context, id int64) (store.User, error) {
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

func newEngine(svc sourcesdomain.Service, _ *fakeLookup, userID int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(asUser(userID))
	h := sourceshandler.NewHandler(svc, querydomain.NewService(svc, nil))
	h.RegisterRoutes(r)
	return r
}

func activeLookup(id int64) *fakeLookup {
	return &fakeLookup{users: map[int64]store.User{
		id: {ID: id, IsActive: true},
	}}
}

func TestSources_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 0)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestSources_UIList_Paged(t *testing.T) {
	svc := &fakeSvc{page: listing.Result[sourcesdomain.Source]{
		Items: []sourcesdomain.Source{{
			ID: 1, Slug: "s1", Permissions: []string{},
			Connection: &sourcesdomain.ConnectionRef{Slug: "ch", Name: "CH"},
		}},
		Total: 42,
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources?limit=10&offset=20&q=prod&sort=slug&order=desc&access=use", nil)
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
	assert.Equal(t, 42, env.Data.Total)
	require.Len(t, env.Data.Items, 1)
	assert.Equal(t, "s1", env.Data.Items[0]["slug"])
	assert.Equal(t, map[string]any{"slug": "ch", "name": "CH"}, env.Data.Items[0]["connection"])

	assert.Equal(t, sourcesdomain.ListQuery{
		Search: "prod",
		Access: sourcesdomain.ListAccessUse,
		Sort:   listing.Sort{Key: "slug", Desc: true},
		Page:   listing.Page{Limit: 10, Offset: 20},
	}, svc.pageQuery)
}

func TestSources_UIList_InvalidParams(t *testing.T) {
	cases := map[string]error{
		"limit=abc":  nil,
		"sort=bogus": listing.Invalid("sort", "unknown key %q", "bogus"),
	}
	for query, svcErr := range cases {
		svc := &fakeSvc{pageErr: svcErr}
		r := newEngine(svc, activeLookup(7), 7)
		req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources?"+query, nil)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, http.StatusOK, w.Code, query)
		assert.Contains(t, w.Body.String(), `"result":false`, query)
		assert.Contains(t, w.Body.String(), `invalid `, query)
	}
}

func TestSources_UIList_InternalError(t *testing.T) {
	svc := &fakeSvc{pageErr: errors.New("db down")}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.NotContains(t, w.Body.String(), "db down")
}

func TestSources_RoleBindings_ForwardsTheListQuery(t *testing.T) {
	svc := &fakeSvc{bindings: []sourcesdomain.RoleBinding{{Role: "tlsc-viewer", User: &sourcesdomain.RoleBindingUser{ID: 3, Username: "bob"}}}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/s1/role-bindings?subject=user&q=bo&sort=role&limit=5", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"items":[{"user":{"username":"bob"`)
	assert.Equal(t, sourcesdomain.RoleBindingQuery{
		Subject: "user",
		Search:  "bo",
		Sort:    listing.Sort{Key: "role"},
		Page:    listing.Page{Limit: 5},
	}, svc.bindingQuery)
}

func TestSources_GetOne_NotFound(t *testing.T) {
	svc := &fakeSvc{getErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/ghost", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestSources_Create_HappyPath(t *testing.T) {
	svc := &fakeSvc{createOut: "new"}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources",
		strings.NewReader(`{"kind":"clickhouse","slug":"new","name":"n"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"slug":"new"`)
}

func TestSources_Create_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{createErr: sourcesdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestSources_Create_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{createFE: sourcesdomain.FieldErrors{"name": "required"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources",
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

func TestSources_Patch_NotFound(t *testing.T) {
	svc := &fakeSvc{updateErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/sources/ghost",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestSources_Patch_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{updateErr: sourcesdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch, "/ui/v1/sources/s",
		strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestSources_Delete_HappyPath_EchoesSlug(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/sources/abc", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source abc has been deleted")
}

func TestSources_Delete_NotFound(t *testing.T) {
	svc := &fakeSvc{deleteErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete, "/ui/v1/sources/x", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestSources_RoleBindings_NotFound(t *testing.T) {
	svc := &fakeSvc{bindingErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/x/role-bindings", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestSources_GrantMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		chg  bool
		emsg string
	}{
		{"granted", true, "Role has been granted"},
		{"already", false, "Grant already exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeSvc{grantChg: tc.chg}
			r := newEngine(svc, activeLookup(7), 7)
			req := httptest.NewRequest(http.MethodPost,
				"/ui/v1/sources/x/grant-role", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			assert.Contains(t, w.Body.String(), tc.emsg)
		})
	}
}

func TestSources_RevokeMessages(t *testing.T) {
	for _, tc := range []struct {
		name string
		chg  bool
		emsg string
	}{
		{"revoked", true, "Grant has been revoked"},
		{"missing", false, "Grant does not exist"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeSvc{revokeChg: tc.chg}
			r := newEngine(svc, activeLookup(7), 7)
			req := httptest.NewRequest(http.MethodPost,
				"/ui/v1/sources/x/revoke-role", strings.NewReader(`{}`))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			assert.Contains(t, w.Body.String(), tc.emsg)
		})
	}
}

func TestSources_Grant_NotFound(t *testing.T) {
	svc := &fakeSvc{grantErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/x/grant-role", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestFetchData_SourceNotFound_ExistenceMasked(t *testing.T) {
	svc := &fakeSvc{fetchErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/ghost/data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestFetchData_UnsupportedKind(t *testing.T) {
	svc := &fakeSvc{fetchErr: &sourcesdomain.UnsupportedKindError{Kind: "no-such-kind"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "Unsupported source kind: no-such-kind")
}

func TestFetchData_HappyPath(t *testing.T) {
	ts := time.Date(2026, 11, 24, 10, 0, 0, 123456789, time.UTC)
	svc := &fakeSvc{fetchData: sourcesdomain.ReadResult{
		Columns: []sourcesdomain.ReadColumn{
			{Name: "body", Type: "String", JSONString: true},
			{Name: "level", Type: "String"},
			{Name: "n", Type: "UInt64"},
			{Name: "ts", Type: "DateTime64(9)"},
		},
		Rows: []sourcesdomain.ReadRow{{
			Time:   ts,
			Values: []any{`{"big": 12345678901234567890}`, "error", uint64(18446744073709551615), ts},
		}},
		QueryColumns:   []sourcesdomain.ParsedColumn{{Name: "body", RootName: "body"}},
		SeverityColumn: "level",
		Failures:       sourcesdomain.StreamFailures{Attempted: 3, Failed: 1, FirstError: "boom"},
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data", strings.NewReader(`{"limit":5}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	var env struct {
		Result bool `json:"result"`
		Data   struct {
			Columns []map[string]any  `json:"columns"`
			Rows    []json.RawMessage `json:"rows"`
			Message *string           `json:"message"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env), w.Body.String())
	require.True(t, env.Result, w.Body.String())
	require.Len(t, env.Data.Columns, 1)
	require.Len(t, env.Data.Rows, 1)
	assert.JSONEq(t, `{
		"time": {"unixtime": 1795514400123, "datetime": "2026-11-24 10:00:00", "microseconds": "123456"},
		"severity": "error",
		"data": {
			"body": {"big": 12345678901234567890},
			"level": "error",
			"n": 18446744073709551615,
			"ts": "2026-11-24T10:00:00.123456789Z"
		}
	}`, string(env.Data.Rows[0]))
	assert.Contains(t, string(env.Data.Rows[0]), `12345678901234567890`)
	assert.Contains(t, string(env.Data.Rows[0]), `18446744073709551615`)
	require.NotNil(t, env.Data.Message)
	assert.Equal(t, "1 of 3 log streams could not be read, so these results are incomplete. First error: boom", *env.Data.Message)
}

func TestFetchData_LimitedMessage(t *testing.T) {
	svc := &fakeSvc{fetchData: sourcesdomain.ReadResult{
		Rows:    []sourcesdomain.ReadRow{{}, {}},
		Matched: 7,
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data", strings.NewReader(`{"limit":2}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"message":"Displaying limited results: Only 2 out of 7 matching entries are shown."`)
	assert.Contains(t, w.Body.String(), `"time":{"datetime":"","microseconds":"000000","unixtime":0}`)
}

func TestFetchDataAndGraph_FlatShape(t *testing.T) {
	svc := &fakeSvc{combData: sourcesdomain.DataAndGraph{
		Graph: sourcesdomain.Histogram{Buckets: []sourcesdomain.Bucket{{Time: time.UnixMilli(2000), Count: 4}}, Total: 4},
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data-and-graph", strings.NewReader(`{"from":1000,"to":5000}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"data":{"columns":[],"rows":[],"message":null,"warnings":[],"stopped":"","next_page_token":"","graph":{"timestamps":[1000,2000,5000],"data":{"Rows":[0,4,0]},"total":4}}`)
}

func TestFetchGraphData_GroupsKeepTheirExplorerNames(t *testing.T) {
	info := "info"
	svc := &fakeSvc{graphData: sourcesdomain.Histogram{Grouped: true, Total: 3, Buckets: []sourcesdomain.Bucket{
		{Time: time.UnixMilli(2000), Count: 1},
		{Time: time.UnixMilli(2000), Group: &info, Count: 2},
		{Time: time.UnixMilli(2000), Other: true, Count: 5},
	}}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/graph-data", strings.NewReader(`{"from":2000,"to":3000}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"timestamps":[2000,3000]`)
	assert.Contains(t, w.Body.String(), `"__none__":[1,0]`)
	assert.Contains(t, w.Body.String(), `"info":[2,0]`)
	assert.Contains(t, w.Body.String(), `"__others__":[5,0]`)
}

func TestFetchData_DataSourceError_SurfacedVisibly(t *testing.T) {
	svc := &fakeSvc{fetchErr: &sourcesdomain.DataSourceError{Err: errors.New("query failed")}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "query failed")
}

func TestFetchData_FetchFieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{fetchFE: map[string]string{"limit": "must be > 0"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Validation struct {
			Columns map[string]string `json:"columns"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, "must be > 0", env.Validation.Columns["limit"])
}

func TestFetchGraphData_HappyPath(t *testing.T) {
	svc := &fakeSvc{graphData: sourcesdomain.Histogram{Total: 9}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/graph-data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"total":9`)
}

func TestFetchGraphData_QueriesComeWithTheAnswerAndWithTheError(t *testing.T) {
	queries := []sourcesdomain.SentQuery{{ID: "q-1", SQL: "SELECT 1"}}
	for name, svc := range map[string]*fakeSvc{
		"answer": {graphData: sourcesdomain.Histogram{Queries: queries}},
		"error":  {graphData: sourcesdomain.Histogram{Queries: queries}, graphErr: &sourcesdomain.DataSourceError{Err: errors.New("too slow")}},
	} {
		r := newEngine(svc, activeLookup(7), 7)
		req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s/graph-data", strings.NewReader(`{}`))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Contains(t, w.Body.String(), `"queries":[{"id":"q-1","sql":"SELECT 1"}]`, name)
	}

	r := newEngine(&fakeSvc{graphErr: &sourcesdomain.DataSourceError{Err: errors.New("too slow")}}, activeLookup(7), 7)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s/graph-data", strings.NewReader(`{}`)))
	assert.NotContains(t, w.Body.String(), "queries")
	assert.Contains(t, w.Body.String(), "too slow")
}

func TestContextColumnsData_HappyPath_AlwaysEmitsEnvelope(t *testing.T) {
	svc := &fakeSvc{ctxAllData: map[string]any{"container": []string{"a", "b"}}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/s/context-columns-data", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"container":["a","b"]`)
}

func TestContextColumnsData_ImplError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{ctxAllErr: &sourcesdomain.DataSourceError{Err: errors.New("docker not reachable")}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/s/context-columns-data", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "docker not reachable")
}

func TestContextColumnsData_SourceNotFound(t *testing.T) {
	svc := &fakeSvc{ctxAllErr: sourcesdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/ghost/context-columns-data", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestAutocomplete_HappyPath(t *testing.T) {
	svc := &fakeSvc{autoData: map[string]any{"incomplete": false}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/autocomplete", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"incomplete":false`)
}

func TestJSONKeys_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{keysFE: map[string]string{"column": "required"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/json-keys", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env struct {
		Validation struct {
			Columns map[string]string `json:"columns"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.Equal(t, "required", env.Validation.Columns["column"])
}

func TestDataAndGraph_ImplError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{combErr: &sourcesdomain.DataSourceError{Err: errors.New("combined unsupported")}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/data-and-graph", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "combined unsupported")
}

func TestContextColumnData_PayloadIsNotDoubleNested(t *testing.T) {
	svc := &fakeSvc{ctxOneData: []string{"a", "b"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/s/context-column-data", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), `"data":["a","b"]`)
	assert.NotContains(t, w.Body.String(), `"data":{"data":`)
}

func TestSources_ContextColumnData_PayloadIsTheEnvelopeData(t *testing.T) {
	svc := &fakeSvc{ctxOneData: []map[string]any{
		{"name": "api-1", "status": "Running"},
		{"name": "api-2", "status": "Pending"},
	}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s1/context-column-data",
		strings.NewReader(`{"column":"pods","params":{}}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	var env struct {
		Result bool             `json:"result"`
		Data   []map[string]any `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env),
		"data must decode as an array, not an object: %s", w.Body.String())
	assert.True(t, env.Result)
	require.Len(t, env.Data, 2)
	assert.Equal(t, "api-1", env.Data[0]["name"])
}

func TestFetchData_DecodesReadInput(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, activeLookup(7), 7)
	body := `{"columns":"body","query":"level='error'","raw_query":"1=1","from":1795600800123,"to":"now",` +
		`"limit":50,"group_by":"level","context_columns":{"container":["api"]}}`
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s/data", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	before := time.Now()
	r.ServeHTTP(httptest.NewRecorder(), req)

	require.Equal(t, 1, svc.fetchCalls)
	in := svc.fetchIn
	assert.Equal(t, "body", in.Columns)
	assert.Equal(t, "level='error'", in.Query)
	assert.Equal(t, "1=1", in.RawQuery)
	assert.Equal(t, 50, in.Limit)
	assert.Equal(t, "level", in.GroupBy)
	assert.Equal(t, 1000, in.MaxGroups)
	assert.Equal(t, map[string]any{"container": []any{"api"}}, in.ContextColumns)
	assert.Equal(t, time.UnixMilli(1795600800123).UTC(), in.Range.From)
	assert.False(t, in.Range.To.Before(before.Add(-time.Second)))
}

func TestFetchData_BadTimeIsAFieldError(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s/data",
		strings.NewReader(`{"from":"yesterday","to":"now"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, 1, svc.fetchCalls, "the service still runs, so the access check comes first")
	assert.Equal(t, map[string]string{"from": "Invalid value given. Expect int timestamp or related str"}, svc.fetchInputErrs)
	assert.Contains(t, w.Body.String(), `"from":"Invalid value given. Expect int timestamp or related str"`)
}

func TestFetchData_BrokenBody(t *testing.T) {
	for _, body := range []string{"", "{"} {
		svc := &fakeSvc{}
		r := newEngine(svc, activeLookup(7), 7)
		req := httptest.NewRequest(http.MethodPost, "/ui/v1/sources/s/data", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assert.Equal(t, 0, svc.fetchCalls)
		assert.Contains(t, w.Body.String(), `"result":false`, body)
	}
}
