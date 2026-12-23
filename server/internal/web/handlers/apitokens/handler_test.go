package apitokens_test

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
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	tokenshandler "github.com/iamtelescope/telescope/internal/web/handlers/apitokens"
)

type fakeSvc struct {
	listQuery    tokensdomain.ListQuery
	listOut      []tokensdomain.Token
	listErr      error
	createOut    tokensdomain.Token
	createErr    error
	createFields tokensdomain.FieldErrors
	deleteErr    error
	deletedFor   int64
	deletedSlugs []string
	createdFor   int64
	createdNm    string
}

func (f *fakeSvc) ListForUser(_ context.Context, _ model.Principal, q tokensdomain.ListQuery) (listing.Result[tokensdomain.Token], error) {
	f.listQuery = q
	if f.listErr != nil {
		return listing.Result[tokensdomain.Token]{}, f.listErr
	}
	items := f.listOut
	if items == nil {
		items = []tokensdomain.Token{}
	}
	return listing.Result[tokensdomain.Token]{Items: items, Total: len(items)}, nil
}

func (f *fakeSvc) Create(_ context.Context, caller model.Principal, in tokensdomain.CreateInput) (tokensdomain.Token, tokensdomain.FieldErrors, error) {
	if f.createErr != nil {
		return tokensdomain.Token{}, nil, f.createErr
	}
	f.createdFor = caller.ID
	f.createdNm = in.Name
	return f.createOut, f.createFields, nil
}

func (f *fakeSvc) ListFor(ctx context.Context, owner model.Principal, q tokensdomain.ListQuery) (listing.Result[tokensdomain.Token], error) {
	return f.ListForUser(ctx, owner, q)
}

func (f *fakeSvc) CreateFor(ctx context.Context, _, owner model.Principal, in tokensdomain.CreateInput) (tokensdomain.Token, tokensdomain.FieldErrors, error) {
	return f.Create(ctx, owner, in)
}

func (f *fakeSvc) DeleteFor(ctx context.Context, _, owner model.Principal, slugs []string) error {
	return f.DeleteForUser(ctx, owner, slugs)
}

func (f *fakeSvc) DeleteOneFor(context.Context, model.Principal, model.Principal, string, string) error {
	return nil
}

func (f *fakeSvc) DeleteOneForUser(context.Context, model.Principal, string, string) error {
	return nil
}

func (f *fakeSvc) RevokeCurrent(context.Context, model.Principal) error {
	return nil
}

func (f *fakeSvc) DeleteForUser(_ context.Context, caller model.Principal, slugs []string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deletedFor = caller.ID
	f.deletedSlugs = slugs
	return nil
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

func newEngine(svc tokensdomain.Service, userID int64) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(asUser(userID))
	h := tokenshandler.NewHandler(svc)
	h.RegisterRoutes(r)
	return r
}

func TestList_HappyPath(t *testing.T) {
	svc := &fakeSvc{listOut: []tokensdomain.Token{
		{ID: 1, UserID: 7, Secret: "abc", Name: "ci"},
	}}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/api-tokens", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"name":"ci"`)
}

func TestList_ForwardsTheListQuery(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/api-tokens?q=ci&sort=name&order=desc&limit=5&offset=5", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"items":[]`)
	assert.Equal(t, tokensdomain.ListQuery{
		Search: "ci",
		Sort:   listing.Sort{Key: "name", Desc: true},
		Page:   listing.Page{Limit: 5, Offset: 5},
	}, svc.listQuery)
}

func TestList_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/api-tokens", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnauthorized, w.Code)
	assert.Contains(t, w.Body.String(), "authentication required")
}

func TestList_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{listErr: errors.New("db down")}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/api-tokens", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Result)

	assert.Equal(t, []string{"internal server error"}, env.Errors)
}

func TestCreate_HappyPath_WireShape(t *testing.T) {
	svc := &fakeSvc{createOut: tokensdomain.Token{
		ID: 9, UserID: 7, Secret: "tk", Name: "ci",
	}}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens", strings.NewReader(`{"name":"ci"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int64(7), svc.createdFor,
		"service must be called with the session user id")
	assert.Equal(t, "ci", svc.createdNm)
	body := w.Body.String()
	assert.Contains(t, body, `"name":"ci"`)
	assert.Contains(t, body, `"API token ci has been created"`,
		"success message must echo the token name")
}

func TestCreate_InvalidName_MarkInvalid(t *testing.T) {
	svc := &fakeSvc{createFields: tokensdomain.FieldErrors{"name": "name is required"}}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens", strings.NewReader(`{"name":""}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var env struct {
		Validation struct {
			Result  bool              `json:"result"`
			Columns map[string]string `json:"columns"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	assert.False(t, env.Validation.Result)
	assert.Equal(t, "name is required", env.Validation.Columns["name"])
}

func TestCreate_BadJSON_200WithErrors(t *testing.T) {
	r := newEngine(&fakeSvc{}, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens", strings.NewReader(`{not json`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestCreate_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{createErr: errors.New("boom")}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens", strings.NewReader(`{"name":"ci"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "internal server error")
}

func TestCreate_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens", strings.NewReader(`{"name":"ci"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestDelete_HappyPath_PassesIDsThrough(t *testing.T) {
	svc := &fakeSvc{}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens/delete",
		strings.NewReader(`{"slugs":["ci","deploy"]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Equal(t, int64(7), svc.deletedFor)
	assert.Equal(t, []string{"ci", "deploy"}, svc.deletedSlugs)
	assert.Contains(t, w.Body.String(), "API tokens have been deleted")
}

func TestDelete_ServiceError_200WithErrors(t *testing.T) {
	svc := &fakeSvc{deleteErr: errors.New("kaboom")}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens/delete", strings.NewReader(`{"ids":[]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "internal server error")
}

func TestDelete_BadJSON_200WithErrors(t *testing.T) {
	r := newEngine(&fakeSvc{}, 7)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens/delete", strings.NewReader(`not json`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), "invalid request body")
}

func TestDelete_NoUserInfo_401(t *testing.T) {
	r := newEngine(&fakeSvc{}, 0)
	req := httptest.NewRequest(http.MethodPost,
		"/ui/v1/auth/api-tokens/delete", strings.NewReader(`{"ids":[]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	assert.Equal(t, http.StatusUnauthorized, w.Code)
}

func TestList_MarshalsWireTimestampFormat(t *testing.T) {
	svc := &fakeSvc{listOut: []tokensdomain.Token{
		{
			ID: 1, UserID: 7, Name: "ci",
			CreatedAt: time.Date(2026, 5, 15, 12, 30, 45, 999000000,
				time.FixedZone("UTC+3", 3*60*60)),
		},
	}}
	r := newEngine(svc, 7)
	req := httptest.NewRequest(http.MethodGet, "/ui/v1/auth/api-tokens", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	assert.Contains(t, w.Body.String(), `"created":"2026-05-15T09:30:45Z"`)
}
