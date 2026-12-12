package integration

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestRBACGroupRemoveUsers_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	admin := testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	memberA := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	memberB := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	groupID := testutil.CreateGroup(t, s, groupName)
	testutil.AddUserToGroup(t, s, admin.ID, groupID)
	testutil.AddUserToGroup(t, s, memberA.ID, groupID)
	testutil.AddUserToGroup(t, s, memberB.ID, groupID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	url := "/ui/v1/rbac/groups/" + groupName + "/remove-users"

	resp, err := postJSON(t, srv, adminClient, url,
		map[string]any{"usernames": []string{memberA.Username, memberB.Username}})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "happy remove must 200: %s", body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "users removed from group")
	assert.ElementsMatch(t, []int64{admin.ID}, membersOf(t, s, groupID),
		"only the admin should remain")

	resp, err = postJSON(t, srv, adminClient, url,
		map[string]any{"usernames": []string{memberA.Username, memberB.Username}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)

	resp, err = postJSON(t, srv, adminClient, url,
		map[string]any{"usernames": []string{}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)

	resp, err = postJSON(t, srv, adminClient, url,
		map[string]any{"usernames": []string{"no-such-user"}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, decodeEnvelope(t, body).Errors, "user not found")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups/no-such-group/remove-users",
		map[string]any{"usernames": []string{admin.Username}})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "group not found")
}

func TestRBACGroupGrantRevoke_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	_ = testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, groupName)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	grantURL := "/ui/v1/rbac/groups/" + groupName + "/grant-role"
	revokeURL := "/ui/v1/rbac/groups/" + groupName + "/revoke-role"

	resp, err := postJSON(t, srv, adminClient, grantURL,
		map[string]string{"role": "tlsc-admin"})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "grant must 200: %s", body)
	env := decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "Role has been granted")
	assert.Equal(t, 1, roleBindingCountFor(t, s, groupID, "tlsc-admin"))

	resp, err = postJSON(t, srv, adminClient, grantURL,
		map[string]string{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)
	assert.Equal(t, 1, roleBindingCountFor(t, s, groupID, "tlsc-admin"),
		"re-grant must not duplicate the binding row")

	resp, err = postJSON(t, srv, adminClient, grantURL,
		map[string]string{"role": "galactic-emperor"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "Unknown global role: galactic-emperor",
		"role-name validation should reject anything outside Roles[global]")

	resp, err = postJSON(t, srv, adminClient, grantURL,
		map[string]string{"role": "tlsc-owner"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "Unknown global role: tlsc-owner",
		"source/connection role names must NOT pass the global validator")

	resp, err = postJSON(t, srv, adminClient, "/ui/v1/rbac/groups/no-such-group/grant-role",
		map[string]string{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "group not found")

	resp, err = postJSON(t, srv, adminClient, revokeURL,
		map[string]string{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env = decodeEnvelope(t, body)
	require.True(t, env.Result)
	assert.Contains(t, env.Messages, "Role has been revoked")
	assert.Equal(t, 0, roleBindingCountFor(t, s, groupID, "tlsc-admin"))

	resp, err = postJSON(t, srv, adminClient, revokeURL,
		map[string]string{"role": "tlsc-admin"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.True(t, decodeEnvelope(t, body).Result)

	resp, err = postJSON(t, srv, adminClient, revokeURL,
		map[string]string{"role": "galactic-emperor"})
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "Unknown global role: galactic-emperor")
}

func roleBindingCountFor(t *testing.T, s any, groupID int64, role string) int {
	t.Helper()
	ss, ok := s.(*pgstore.Store)
	if !ok {
		t.Fatalf("roleBindingCountFor: unsupported store type %T", s)
	}
	var n int
	err := ss.Pool().QueryRow(context.Background(),
		`SELECT count(*)::int FROM global_role_bindings WHERE group_id = $1 AND role = $2`,
		groupID, role).Scan(&n)
	require.NoError(t, err)
	return n
}
