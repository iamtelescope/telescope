package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestUIv1Users_SetActive_BlocksExistingSessionImmediately(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	targetClient := newCookieClient(t)
	loginAsUser(t, srv, targetClient, targetUsername, "p@ssword12")

	resp, err := targetClient.Get(srv.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "session must work before being blocked: %s", body)

	resp, err = postJSON(t, srv, adminClient,
		"/ui/v1/rbac/users/"+url.PathEscape(target.Username)+"/set-active",
		map[string]any{"is_active": false})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "set-active must 200: %s", body)
	var env struct {
		Result bool `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	assert.True(t, env.Result)

	resp, err = targetClient.Get(srv.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"a blocked user's existing session must stop working immediately: %s", body)

	resp, err = testutil.PostForm(t, srv, newCookieClient(t), "/login",
		url.Values{"username": {targetUsername}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"a blocked user must not be able to log back in with the correct password")
}

func TestUIv1Users_SetActive_NonAdminForbidden(t *testing.T) {
	s := requireStore(t)

	nonAdminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	nonAdminClient := newCookieClient(t)
	loginAsUser(t, srv, nonAdminClient, nonAdminUsername, "p@ssword12")

	resp, err := postJSON(t, srv, nonAdminClient,
		"/ui/v1/rbac/users/"+url.PathEscape(target.Username)+"/set-active",
		map[string]any{"is_active": false})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "insufficient permissions")
}

func TestUIv1Users_RegenerateInvite_ClearsPasswordAndCodeIsRedeemable(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "oldpassword1")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := postJSON(t, srv, adminClient,
		"/ui/v1/rbac/users/"+url.PathEscape(target.Username)+"/regenerate-invite", nil)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "regenerate-invite must 200: %s", body)

	var env struct {
		Data struct {
			InviteCode string `json:"invite_code"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	require.NotEmpty(t, env.Data.InviteCode)

	resp, err = testutil.PostForm(t, srv, newCookieClient(t), "/login",
		url.Values{"username": {targetUsername}, "password": {"oldpassword1"}})
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, "the old password must be cleared")

	resp, err = testutil.PostForm(t, srv, newCookieClient(t), "/login",
		url.Values{"username": {targetUsername}, "password": {env.Data.InviteCode}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusOK, resp.StatusCode,
		"a valid regenerated invite code must walk the user to set-password: %s", body)
}

func TestUIv1Users_SetActive_UnknownUser(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := postJSON(t, srv, adminClient, "/ui/v1/rbac/users/9999999/set-active",
		map[string]any{"is_active": false})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), `"result":false`)
	assert.Contains(t, string(body), "user not found")
}

func TestUIv1Users_RegenerateInvite_EndsTargetSession(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	targetClient := newCookieClient(t)
	loginAsUser(t, srv, targetClient, targetUsername, "p@ssword12")

	resp, err := postJSON(t, srv, adminClient,
		"/ui/v1/rbac/users/"+url.PathEscape(target.Username)+"/regenerate-invite", nil)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "regenerate-invite must 200: %s", body)

	resp, err = targetClient.Get(srv.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"a credential reset must end the target's existing session: %s", body)
}

func TestSetPassword_InactiveUserCannotRedeemInvite(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	u, code := createPendingInviteUser(t, s)
	require.NoError(t, s.SetUserActive(ctx, u.ID, false))

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, srv, newCookieClient(t), "/set-password", url.Values{
		"username":         {u.Username},
		"code":             {code},
		"new_password":     {"inactivepassword1"},
		"confirm_password": {"inactivepassword1"},
	})
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

	reloaded, err := s.GetUserByUsername(ctx, u.Username)
	require.NoError(t, err)
	assert.Nil(t, reloaded.PasswordHash, "an inactive user must not be able to set a password")
	assert.NotNil(t, reloaded.InviteCodeHash, "the invite must not be spent by an inactive user")
}

func TestUIv1Users_RegenerateInvite_NonLocalUserRejected(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")

	providerID := testutil.UniqueProviderID(t)
	gh, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:       testutil.UniqueUsername(t),
		Provider:       "github",
		ProviderUserID: &providerID,
		IsActive:       true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), gh.ID) })

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	resp, err := postJSON(t, srv, adminClient,
		"/ui/v1/rbac/users/"+url.PathEscape(gh.Username)+"/regenerate-invite", nil)
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "only local users can be issued an invite code")
}

func TestUIv1Users_GrantAndRevokeGlobalRole(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "p@ssword12")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	targetClient := newCookieClient(t)
	loginAsUser(t, srv, targetClient, targetUsername, "p@ssword12")

	userPath := "/ui/v1/rbac/users/" + url.PathEscape(target.Username)

	type userEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Roles []string `json:"roles"`
		} `json:"data"`
	}
	type whoamiEnv struct {
		Data struct {
			Permissions []string `json:"permissions"`
		} `json:"data"`
	}
	getUser := func() userEnv {
		t.Helper()
		resp, err := adminClient.Get(srv.URL + userPath)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
		var env userEnv
		require.NoError(t, json.Unmarshal(body, &env))
		require.True(t, env.Result, "%s", body)
		return env
	}
	targetPermissions := func() []string {
		t.Helper()
		resp, err := targetClient.Get(srv.URL + "/ui/v1/auth/whoami")
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
		var env whoamiEnv
		require.NoError(t, json.Unmarshal(body, &env))
		return env.Data.Permissions
	}

	require.NotNil(t, getUser().Data.Roles, "roles must marshal as [] when empty")
	assert.Empty(t, getUser().Data.Roles)
	assert.NotContains(t, targetPermissions(), "global_create_source")

	resp, err := postJSON(t, srv, adminClient, userPath+"/grant-role", map[string]any{"role": "tlsc-source-manager"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "Role has been granted")

	assert.Equal(t, []string{"tlsc-source-manager"}, getUser().Data.Roles)
	assert.Contains(t, targetPermissions(), "global_create_source",
		"a role bound directly to the user must grant its permissions")

	resp, err = postJSON(t, srv, adminClient, userPath+"/revoke-role", map[string]any{"role": "tlsc-source-manager"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), "Role has been revoked")

	assert.Empty(t, getUser().Data.Roles)
	assert.NotContains(t, targetPermissions(), "global_create_source")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/users/9999999/grant-role", map[string]any{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Contains(t, string(body), "user not found")

	resp, err = postJSON(t, srv, targetClient, userPath+"/grant-role", map[string]any{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"a user without grant_global_role must not be able to grant themselves a role: %s", body)
}
