package integration

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func forbiddenKeys(path string, v any, out *[]string) {
	switch x := v.(type) {
	case map[string]any:
		for k, child := range x {
			lk := strings.ToLower(k)
			if lk == "id" || lk == "uid" || strings.HasSuffix(lk, "_id") || lk == "ids" {
				*out = append(*out, path+"."+k)
			}
			forbiddenKeys(path+"."+k, child, out)
		}
	case []any:
		for _, child := range x {
			forbiddenKeys(path+"[]", child, out)
		}
	}
}

func TestUIv1_NoDatabaseKeysInResponses(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	group := testutil.UniqueGroupName(t)
	groupID := testutil.CreateGroup(t, s, group)
	testutil.AddUserToGroup(t, s, admin.ID, groupID)
	connSlug := testutil.UniqueSlug(t, "conn")
	connID := testutil.CreateConnection(t, s, "clickhouse", connSlug, validClickhouseData)
	srcSlug := testutil.UniqueSlug(t, "src")
	srcID := testutil.CreateSource(t, s, "clickhouse", srcSlug, &connID)
	testutil.GrantSourceRoleToUserFixture(t, s, srcID, admin.ID, "tlsc-owner")
	_, err := s.CreateSavedView(t.Context(), savedViewParams(srcID, admin.ID, "errors", "personal"))
	require.NoError(t, err)

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := sessionFor(t, srv, admin)
	_, env := uiCall(t, srv, client, http.MethodPost, "/ui/v1/auth/api-tokens", map[string]any{"name": "ci"})
	require.True(t, env.Result, "%v", env.Errors)

	user := url.PathEscape(admin.Username)
	for _, path := range []string{
		"/ui/v1/auth/whoami", "/ui/v1/auth/api-tokens", "/ui/v1/config",
		"/ui/v1/connections", "/ui/v1/connections/" + connSlug,
		"/ui/v1/connections/" + connSlug + "/role-bindings?subject=user",
		"/ui/v1/sources", "/ui/v1/sources/" + srcSlug,
		"/ui/v1/sources/" + srcSlug + "/role-bindings?subject=user",
		"/ui/v1/sources/" + srcSlug + "/saved-views", "/ui/v1/sources/" + srcSlug + "/saved-views/errors",
		"/ui/v1/rbac/users", "/ui/v1/rbac/users/" + user, "/ui/v1/rbac/simple-users",
		"/ui/v1/rbac/groups", "/ui/v1/rbac/groups/" + group, "/ui/v1/rbac/groups/" + group + "/members",
		"/ui/v1/rbac/simple-groups", "/ui/v1/rbac/roles", "/ui/v1/service-accounts",
	} {
		resp, err := client.Get(srv.URL + path)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, path)
		var decoded map[string]any
		require.NoError(t, json.Unmarshal(body, &decoded), path)
		require.Equal(t, true, decoded["result"], "%s: %s", path, body)
		var found []string
		forbiddenKeys("", decoded["data"], &found)
		require.Empty(t, found, "%s carries database keys: %s", path, body)
	}
}

func TestUIv1_UsernameWithASlashIsAnAddress(t *testing.T) {
	s := requireStore(t)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	odd := testutil.CreateLocalUser(t, s, "ops/"+testutil.UniqueUsername(t)+"@example.com", "p@ssword12")

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	code, env := uiCall(t, srv, sessionFor(t, srv, admin), http.MethodGet, "/ui/v1/rbac/users/"+url.PathEscape(odd.Username), nil)
	require.Equal(t, http.StatusOK, code)
	require.True(t, env.Result, "%v", env.Errors)
	var got struct {
		Username string `json:"username"`
	}
	require.NoError(t, json.Unmarshal(env.Data, &got))
	require.Equal(t, odd.Username, got.Username)
}
