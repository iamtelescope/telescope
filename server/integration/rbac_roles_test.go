package integration

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

type rbacRoleEntry struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Builtin     bool     `json:"builtin"`
	Type        string   `json:"type"`
	Permissions []string `json:"permissions"`
	Users       int      `json:"users"`
	Groups      int      `json:"groups"`
}

func TestRBACRoles_FullParity(t *testing.T) {
	s := requireStore(t)

	adminUsername := testutil.UniqueUsername(t)
	nonAdminUsername := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)

	admin := testutil.CreateLocalUser(t, s, adminUsername, "p@ssword12")
	_ = testutil.CreateLocalUser(t, s, nonAdminUsername, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, groupName)

	testutil.AddGlobalRoleBinding(t, s, groupID, "tlsc-admin")
	testutil.AddUserToGroup(t, s, admin.ID, groupID)

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)

	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")

	nonAdminClient := newCookieClient(t)
	loginAsUser(t, srv, nonAdminClient, nonAdminUsername, "p@ssword12")
	for _, path := range []string{
		"/ui/v1/rbac/roles",
		"/ui/v1/rbac/roles/global/tlsc-admin",
	} {
		resp, err := nonAdminClient.Get(srv.URL + path)
		require.NoError(t, err, "GET %s", path)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusForbidden, resp.StatusCode,
			"non-admin must 403 on %s: %s", path, body)
	}

	resp, err := adminClient.Get(srv.URL + "/ui/v1/rbac/roles?limit=200")
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, "list must 200: %s", body)

	var listEnv struct {
		Result bool `json:"result"`
		Data   struct {
			Items []rbacRoleEntry `json:"items"`
			Total int             `json:"total"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &listEnv))
	require.True(t, listEnv.Result)

	require.GreaterOrEqual(t, len(listEnv.Data.Items), 12,
		"every role in the static catalogue must surface in the list response")
	assert.Equal(t, len(listEnv.Data.Items), listEnv.Data.Total)

	adminRow := findRoleRow(t, listEnv.Data.Items, "global", "tlsc-admin")
	assert.Equal(t, 1, adminRow.Groups,
		"the seeded global_role_binding (group_id) must add 1 to the admin role's groups count")
	assert.Equal(t, 0, adminRow.Users)
	assert.Contains(t, adminRow.Permissions, "grant_global_role",
		"global/admin role must carry the grant_global_role permission")

	ownerRow := findRoleRow(t, listEnv.Data.Items, "source", "tlsc-owner")
	assert.Equal(t, 0, ownerRow.Users)
	assert.Equal(t, 0, ownerRow.Groups)

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/roles/global/tlsc-admin")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var detailEnv struct {
		Result bool          `json:"result"`
		Data   rbacRoleEntry `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &detailEnv))
	require.True(t, detailEnv.Result)
	assert.Equal(t, "tlsc-admin", detailEnv.Data.Slug)
	assert.Equal(t, "Admin", detailEnv.Data.Name)
	assert.True(t, detailEnv.Data.Builtin)
	assert.Equal(t, "global", detailEnv.Data.Type)
	assert.Equal(t, 1, detailEnv.Data.Groups)

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/roles/global/nope")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	env := decodeEnvelope(t, body)
	assert.False(t, env.Result)
	assert.Contains(t, env.Errors, "role of type global and slug nope does not exist")

	resp, err = adminClient.Get(srv.URL + "/ui/v1/rbac/roles/bogus/whatever")
	require.NoError(t, err)
	body = readAndClose(t, resp)
	env = decodeEnvelope(t, body)
	assert.Contains(t, env.Errors, "role of type bogus and slug whatever does not exist")
}

func findRoleRow(t *testing.T, rows []rbacRoleEntry, kind, slug string) rbacRoleEntry {
	t.Helper()
	for _, r := range rows {
		if r.Type == kind && r.Slug == slug {
			return r
		}
	}
	t.Fatalf("role %s/%s not found in /rbac/roles response (%d rows)", kind, slug, len(rows))
	return rbacRoleEntry{}
}
