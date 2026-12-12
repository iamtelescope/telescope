package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUI_Whoami_HappyPath(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	got, err := s.GetUserByID(context.Background(), user.ID)
	require.NoError(t, err)
	require.Equal(t, "Test", got.FirstName)
	require.Equal(t, "User", got.LastName)

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	loginResp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	loginResp.Body.Close()
	require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

	resp, err := client.Get(ts.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var env struct {
		Result     bool     `json:"result"`
		Messages   []string `json:"messages"`
		Errors     []string `json:"errors"`
		Validation struct {
			Result   bool              `json:"result"`
			Fields   map[string]string `json:"fields"`
			NonField []string          `json:"non_field"`
		} `json:"validation"`
		Data struct {
			Username    string   `json:"username"`
			FirstName   string   `json:"first_name"`
			LastName    string   `json:"last_name"`
			Type        string   `json:"type"`
			AvatarURL   string   `json:"avatar_url"`
			Permissions []string `json:"permissions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))

	assert.True(t, env.Result)
	assert.Empty(t, env.Errors)
	assert.Empty(t, env.Messages)
	assert.True(t, env.Validation.Result)
	assert.NotNil(t, env.Validation.Fields, "fields serializes as {}, never null")
	assert.NotNil(t, env.Validation.NonField, "non_field serializes as [], never null")

	assert.NotContains(t, string(body), `"id"`, "database keys stay inside the server")
	assert.Equal(t, user.Username, env.Data.Username)
	assert.Equal(t, "Test", env.Data.FirstName)
	assert.Equal(t, "User", env.Data.LastName)
	assert.Equal(t, store.ProviderLocal, env.Data.Type,
		"local password user → type=\"local\"")
	assert.Equal(t, "", env.Data.AvatarURL,
		"avatar_url is empty until SocialAccount lands")
	require.NotNil(t, env.Data.Permissions,
		"permissions must serialize as `[]`, never `null` (SPA iterates it)")
	assert.ElementsMatch(t, rbac.OwnPermissionsOf(store.UserKindUser), env.Data.Permissions,
		"a person without roles holds the own permissions only")
}

func TestUI_Whoami_AdminGetsFullPermissionSet(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	loginResp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {admin.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	loginResp.Body.Close()
	require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

	resp, err := client.Get(ts.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var env struct {
		Data struct {
			Permissions []string `json:"permissions"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))

	for _, perm := range []string{
		rbac.PermGlobalReadUser,
		rbac.PermGlobalReadGroup,
		rbac.PermGrantGlobalRole,
		rbac.PermGlobalReadRole,
		rbac.PermGlobalCreateSource,
		rbac.PermGlobalCreateConnection,
	} {
		assert.Contains(t, env.Data.Permissions, perm,
			"admin must have %s for SPA menu", perm)
	}

	assert.GreaterOrEqual(t, len(env.Data.Permissions), 10,
		"admin should receive the full global permission set, not just the menu gates")
}

func TestUI_Whoami_Unauthenticated(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"/ui/v1/* must respond with 401 JSON, not redirect to /login")
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)

	var env struct {
		Result   bool     `json:"result"`
		Errors   []string `json:"errors"`
		Messages []string `json:"messages"`
		Data     any      `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	assert.False(t, env.Result, "401 envelope must have result=false")
	assert.Equal(t, []string{"authentication required"}, env.Errors)
	assert.Empty(t, env.Messages)
	assert.Nil(t, env.Data)
}

func TestUI_AnyPath_UnauthRespondsJSON(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/auth/whoami",
		"/ui/v1/anything-that-doesnt-exist",
	} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequest("GET", ts.URL+path, nil)
			require.NoError(t, err)
			req.Header.Set("Accept", "text/html")
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
		})
	}
}
