package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

type rbacUserListEntry struct {
	Username  string  `json:"username"`
	FirstName string  `json:"first_name"`
	LastName  string  `json:"last_name"`
	LastLogin *string `json:"last_login"`
	IsActive  bool    `json:"is_active"`
	Groups    []struct {
		Slug  string   `json:"slug"`
		Name  string   `json:"name"`
		Roles []string `json:"roles"`
	} `json:"groups"`
}

type rbacSimpleEntry struct {
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
}

func TestRBACUsers_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	admin := testutil.CreateLocalUser(t, s, adminUsername, "p@ssword12")
	nonAdmin := testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	grantSubjectPicker(t, s, nonAdmin.ID)
	groupID := testutil.CreateGroup(t, s, groupName)
	testutil.AddGlobalRoleBinding(t, s, groupID, "tlsc-admin")
	testutil.AddUserToGroup(t, s, admin.ID, groupID)

	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	loginResp, err := testutil.PostForm(t, srv, client, "/login",
		url.Values{"username": {nonAdminUsername}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	loginResp.Body.Close()
	require.Equal(t, http.StatusSeeOther, loginResp.StatusCode,
		"successful login redirects 303 (got status %d)", loginResp.StatusCode)

	var body []byte
	for _, username := range []string{adminUsername, nonAdminUsername} {
		resp, err := client.Get(srv.URL + "/ui/v1/rbac/simple-users?q=" + url.QueryEscape(username))
		require.NoError(t, err)
		body = readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "simple-users must be available to someone who can grant: %s", body)

		var simpleEnv struct {
			Result bool `json:"result"`
			Data   struct {
				Items []rbacSimpleEntry `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &simpleEnv))
		require.True(t, simpleEnv.Result)
		requireUsernameInSimpleList(t, simpleEnv.Data.Items, username)
	}

	resp, err := client.Get(srv.URL + "/ui/v1/rbac/users")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusForbidden, resp.StatusCode,
		"global_read_user gate must 403 non-admins: %s", body)

	var forbiddenEnv struct {
		Result bool     `json:"result"`
		Data   any      `json:"data"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(body, &forbiddenEnv))
	assert.False(t, forbiddenEnv.Result)
	assert.Nil(t, forbiddenEnv.Data, "no user rows leak in the 403 body")

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client2 := &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	loginResp, err = testutil.PostForm(t, srv, client2, "/login",
		url.Values{"username": {adminUsername}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	loginResp.Body.Close()
	require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

	listUsers := func(username string) []rbacUserListEntry {
		resp, err := client2.Get(srv.URL + "/ui/v1/rbac/users?q=" + url.QueryEscape(username))
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "admin must reach /rbac/users: %s", body)
		var listEnv struct {
			Result bool `json:"result"`
			Data   struct {
				Items []rbacUserListEntry `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &listEnv))
		require.True(t, listEnv.Result)
		return listEnv.Data.Items
	}

	adminRow := findUserRow(t, listUsers(adminUsername), adminUsername)
	require.NotNil(t, adminRow.Groups, "admin row must have a non-nil groups slice")
	require.Len(t, adminRow.Groups, 1)
	assert.Equal(t, groupName, adminRow.Groups[0].Name)
	assert.True(t, adminRow.IsActive)

	nonAdminRow := findUserRow(t, listUsers(nonAdminUsername), nonAdminUsername)
	require.NotNil(t, nonAdminRow.Groups,
		"no-groups user must serialise as `[]`, never null (SPA iterates the slice)")
	assert.Empty(t, nonAdminRow.Groups)

	groupsJSON, err := json.Marshal(nonAdminRow.Groups)
	require.NoError(t, err)
	assert.Equal(t, `[]`, string(groupsJSON),
		"empty groups must marshal as JSON []")

	resp, err = client2.Get(srv.URL + "/ui/v1/rbac/users/" + url.PathEscape(adminUsername))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "detail must 200: %s", body)

	var detailEnv struct {
		Result bool              `json:"result"`
		Data   rbacUserListEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detailEnv))
	require.True(t, detailEnv.Result)
	assert.NotContains(t, string(body), `"id"`, "database keys stay inside the server")
	assert.Equal(t, adminUsername, detailEnv.Data.Username)
	require.Len(t, detailEnv.Data.Groups, 1)
	assert.Equal(t, groupName, detailEnv.Data.Groups[0].Name)
	assert.Equal(t, []string{"tlsc-admin"}, detailEnv.Data.Groups[0].Roles,
		"each group carries the global roles it grants")

	resp, err = client2.Get(srv.URL + "/ui/v1/rbac/users/no-such-user")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode,
		"missing user must 200 + result:false (not 404): %s", body)
	var notFoundEnv struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(body, &notFoundEnv))
	assert.False(t, notFoundEnv.Result)
	assert.Contains(t, notFoundEnv.Errors, "user not found")

	resp, err = client2.Get(srv.URL + "/ui/v1/rbac/users/" + strconv.FormatInt(admin.ID, 10))
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var byNumberEnv struct {
		Result bool     `json:"result"`
		Errors []string `json:"errors"`
	}
	require.NoError(t, json.Unmarshal(body, &byNumberEnv))
	assert.False(t, byNumberEnv.Result, "a database key is not an address")
	assert.Contains(t, byNumberEnv.Errors, "user not found")
}

func TestRBACUsers_UnauthGuard(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)

	for _, path := range []string{
		"/ui/v1/rbac/simple-users",
		"/ui/v1/rbac/users",
		"/ui/v1/rbac/users/1",
	} {
		resp, err := client.Get(srv.URL + path)
		require.NoError(t, err, "GET %s", path)
		body := readAndClose(t, resp)

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
			"unauthenticated GET %s must 401: %s", path, body)
		assert.Contains(t, resp.Header.Get("Content-Type"), "application/json",
			"401 body must be JSON, not the SPA HTML")
	}
}

func readAndClose(t *testing.T, resp *http.Response) []byte {
	t.Helper()
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return body
}

func findUserRow(t *testing.T, rows []rbacUserListEntry, username string) rbacUserListEntry {
	t.Helper()
	for _, r := range rows {
		if r.Username == username {
			return r
		}
	}
	t.Fatalf("user %q not found in /rbac/users response (%d rows)", username, len(rows))
	return rbacUserListEntry{}
}

func requireUsernameInSimpleList(t *testing.T, rows []rbacSimpleEntry, username string) {
	t.Helper()
	for _, r := range rows {
		if r.Username == username {
			return
		}
	}
	t.Fatalf("username %q not present in /rbac/simple-users response (%d rows)", username, len(rows))
}

type rbacInviteEntry struct {
	Username        string  `json:"username"`
	Pending         bool    `json:"pending"`
	InviteExpiresAt *string `json:"invite_expires_at"`
	InviteExpired   bool    `json:"invite_expired"`
}

func TestRBACUsers_ExpiredInviteIsVisible(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	adminUsername := testutil.UniqueUsername(t)
	admin := testutil.CreateLocalUser(t, s, adminUsername, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	testutil.AddGlobalRoleBinding(t, s, groupID, "tlsc-admin")
	testutil.AddUserToGroup(t, s, admin.ID, groupID)

	live := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	stale := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, s.SetUserInvite(ctx, live.ID, "hash-live", time.Now().UTC().Add(time.Hour)))
	require.NoError(t, s.SetUserInvite(ctx, stale.ID, "hash-stale", time.Now().UTC().Add(-time.Hour)))

	engine := testutil.NewRouter(t, s)
	srv, client := testutil.NewServer(t, engine)
	loginResp, err := testutil.PostForm(t, srv, client, "/login",
		url.Values{"username": {adminUsername}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	loginResp.Body.Close()
	require.Equal(t, http.StatusSeeOther, loginResp.StatusCode)

	byName := map[string]rbacInviteEntry{}
	for _, username := range []string{adminUsername, live.Username, stale.Username} {
		resp, err := client.Get(srv.URL + "/ui/v1/rbac/users?q=" + url.QueryEscape(username))
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, "admin must reach /rbac/users: %s", body)

		var env struct {
			Result bool `json:"result"`
			Data   struct {
				Items []rbacInviteEntry `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &env))
		require.True(t, env.Result)
		for _, row := range env.Data.Items {
			byName[row.Username] = row
		}
	}

	liveRow, ok := byName[live.Username]
	require.True(t, ok)
	assert.True(t, liveRow.Pending)
	assert.False(t, liveRow.InviteExpired,
		"an invite that has not run out yet must not be reported as expired")
	require.NotNil(t, liveRow.InviteExpiresAt,
		"an outstanding invite must carry its expiry so the screen can show it")

	staleRow, ok := byName[stale.Username]
	require.True(t, ok)
	assert.True(t, staleRow.Pending,
		"an expired invite is still outstanding -- the account has no password")
	assert.True(t, staleRow.InviteExpired,
		"an invite past its expiry must be distinguishable from one still waiting")

	adminRow, ok := byName[admin.Username]
	require.True(t, ok)
	assert.False(t, adminRow.Pending)
	assert.False(t, adminRow.InviteExpired)
	assert.Nil(t, adminRow.InviteExpiresAt,
		"a user with a password has no invite expiry to report")
}
