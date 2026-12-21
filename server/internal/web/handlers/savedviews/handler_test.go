package savedviews_test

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
	"github.com/iamtelescope/telescope/internal/domain/patch"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/store"
	svhandler "github.com/iamtelescope/telescope/internal/web/handlers/savedviews"
)

type fakeSvc struct {
	list       []svdomain.SavedView
	listQuery  svdomain.ListQuery
	one        svdomain.SavedView
	created    svdomain.SavedView
	updated    svdomain.SavedView
	listErr    error
	getErr     error
	createErr  error
	updateErr  error
	deleteErr  error
	createFErr svdomain.FieldErrors
	updateFErr svdomain.FieldErrors
}

func (f *fakeSvc) List(_ context.Context, _ model.Principal, _ string, q svdomain.ListQuery) (listing.Result[svdomain.SavedView], error) {
	f.listQuery = q
	if f.listErr != nil {
		return listing.Result[svdomain.SavedView]{}, f.listErr
	}
	return listing.Result[svdomain.SavedView]{Items: f.list, Total: len(f.list)}, nil
}
func (f *fakeSvc) Get(_ context.Context, _ model.Principal, _, _ string) (svdomain.SavedView, error) {
	return f.one, f.getErr
}
func (f *fakeSvc) Create(_ context.Context, _ model.Principal, _ string, _ svdomain.CreateInput) (svdomain.SavedView, svdomain.FieldErrors, error) {
	return f.created, f.createFErr, f.createErr
}
func (f *fakeSvc) Update(_ context.Context, _ model.Principal, _, _ string, _ svdomain.UpdateInput, _ patch.Mask) (svdomain.SavedView, svdomain.FieldErrors, error) {
	return f.updated, f.updateFErr, f.updateErr
}
func (f *fakeSvc) Delete(_ context.Context, _ model.Principal, _, _, _ string) error {
	return f.deleteErr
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

func newEngine(svc svdomain.Service, _ *fakeLookup, userID int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(asUser(userID))
	h := svhandler.NewHandler(svc)
	h.RegisterRoutes(r)
	return r
}

func activeLookup(id int64) *fakeLookup {
	return &fakeLookup{users: map[int64]store.User{
		id: {ID: id, Username: "test", IsActive: true},
	}}
}

func TestList_HappyPath(t *testing.T) {
	svc := &fakeSvc{list: []svdomain.SavedView{{ID: 1, Name: "vw"}}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/src/saved-views", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"name":"vw"`)
}

func TestList_ForwardsTheListQuery(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/src/saved-views?q=errors&limit=10&offset=20", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, svdomain.ListQuery{Search: "errors", Page: listing.Page{Limit: 10, Offset: 20}}, svc.listQuery)
}

func TestList_SourceNotFound_FailedMessage(t *testing.T) {
	svc := &fakeSvc{listErr: svdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/ghost/saved-views", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestList_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{listErr: errors.New("kaboom")}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/src/saved-views", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)

	assert.Contains(t, w.Body.String(), "internal server error")
}

func TestCaller_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 0)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/sources/src/saved-views", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestGetOne_NotFound(t *testing.T) {
	svc := &fakeSvc{getErr: svdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/src/saved-views/v1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "saved view not found")
}

func TestGetOne_HappyPath(t *testing.T) {
	svc := &fakeSvc{one: svdomain.SavedView{ID: 5, Slug: "v1", Name: "n"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodGet,
		"/ui/v1/sources/src/saved-views/v1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"slug":"v1"`)
	assert.NotContains(t, w.Body.String(), `"id"`, "database keys stay inside the server")
}

func TestCreate_HappyPath(t *testing.T) {
	svc := &fakeSvc{created: svdomain.SavedView{ID: 9, Name: "new"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views",
		strings.NewReader(`{"name":"new"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	body := w.Body.String()
	assert.Contains(t, body, `"name":"new"`)
	assert.Contains(t, body, "View has been created")
}

func TestCreate_BadJSON_FailedMessage(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views", strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestCreate_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{createErr: svdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}

func TestCreate_NotFound_SourceMessage(t *testing.T) {
	svc := &fakeSvc{createErr: svdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "source not found")
}

func TestCreate_LimitReached(t *testing.T) {
	svc := &fakeSvc{createErr: svdomain.ErrLimitReached}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "saved view limit reached")
}

func TestCreate_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{createFErr: svdomain.FieldErrors{"name": "required"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/sources/src/saved-views", strings.NewReader(`{}`))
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
	svc := &fakeSvc{updateErr: svdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch,
		"/ui/v1/sources/src/saved-views/v1", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "saved view not found")
}

func TestUpdate_HappyPath(t *testing.T) {
	svc := &fakeSvc{updated: svdomain.SavedView{ID: 3, Name: "edit"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch,
		"/ui/v1/sources/src/saved-views/v1", strings.NewReader(`{}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	body := w.Body.String()
	assert.Contains(t, body, `"name":"edit"`)
	assert.Contains(t, body, "View has been updated")
}

func TestUpdate_FieldErrors_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{updateFErr: svdomain.FieldErrors{"data": "bad"}}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodPatch,
		"/ui/v1/sources/src/saved-views/v1", strings.NewReader(`{}`))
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
	assert.Equal(t, "bad", env.Validation.Columns["data"])
}

func TestDelete_HappyPath_EchoesViewSlug(t *testing.T) {
	r := newEngine(&fakeSvc{}, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete,
		"/ui/v1/sources/src/saved-views/v1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "View v1 has been deleted")
}

func TestDelete_NotFound(t *testing.T) {
	svc := &fakeSvc{deleteErr: svdomain.ErrNotFound}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete,
		"/ui/v1/sources/src/saved-views/v1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "saved view not found")
}

func TestDelete_InsufficientPermissions(t *testing.T) {
	svc := &fakeSvc{deleteErr: svdomain.ErrInsufficientPermissions}
	r := newEngine(svc, activeLookup(7), 7)
	req := httptest.NewRequest(http.MethodDelete,
		"/ui/v1/sources/src/saved-views/v1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Contains(t, w.Body.String(), "insufficient permissions")
}
