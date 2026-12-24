package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type rbacPage struct {
	Result bool     `json:"result"`
	Errors []string `json:"errors"`
	Data   struct {
		Items []struct {
			Username  string `json:"username"`
			Slug      string `json:"slug"`
			Name      string `json:"name"`
			UserCount int    `json:"user_count"`
		} `json:"items"`
		Total int `json:"total"`
	} `json:"data"`
}

func getRBACPage(t *testing.T, srvURL string, client *http.Client, path string, q url.Values) rbacPage {
	t.Helper()
	resp, err := client.Get(srvURL + path + "?" + q.Encode())
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var p rbacPage
	require.NoError(t, json.Unmarshal(body, &p), body)
	return p
}

func TestRBACLists_Paging(t *testing.T) {
	s := requireStore(t)
	prefix := "l" + testutil.UniqueProviderID(t)[:10]

	adminName := testutil.UniqueUsername(t)
	admin := testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	memberName := prefix + "-a"
	member := testutil.CreateLocalUser(t, s, memberName, "p@ssword12")
	grantSubjectPicker(t, s, member.ID)
	other := testutil.CreateLocalUser(t, s, prefix+"-b", "p@ssword12")
	_ = testutil.CreateLocalUser(t, s, prefix+"-c", "p@ssword12")

	big := testutil.CreateGroup(t, s, prefix+"-big")
	testutil.AddUserToGroup(t, s, member.ID, big)
	testutil.AddUserToGroup(t, s, other.ID, big)
	_ = testutil.CreateGroup(t, s, prefix+"-empty")
	_ = testutil.CreateGroup(t, s, prefix+"-g_x")
	_ = testutil.CreateGroup(t, s, prefix+"-gyx")
	_ = admin

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminName, "p@ssword12")
	memberClient := newCookieClient(t)
	loginAsUser(t, srv, memberClient, memberName, "p@ssword12")

	t.Run("user pages cover the set exactly once", func(t *testing.T) {
		var seen []string
		for offset := 0; offset < 4; offset += 2 {
			p := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/users", url.Values{
				"q": {prefix}, "sort": {"username"}, "limit": {"2"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 3, p.Data.Total)
			for _, it := range p.Data.Items {
				seen = append(seen, it.Username)
			}
		}
		assert.ElementsMatch(t, []string{prefix + "-a", prefix + "-b", prefix + "-c"}, seen)
	})

	t.Run("every user sort key is accepted", func(t *testing.T) {
		for _, key := range []string{"username", "first_name", "last_name", "is_active", "last_login"} {
			p := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/users", url.Values{
				"q": {prefix}, "sort": {key}, "order": {"desc"},
			})
			require.True(t, p.Result, "%s: %v", key, p.Errors)
			assert.Equal(t, 3, p.Data.Total, key)
		}
	})

	t.Run("database keys are not a sort order", func(t *testing.T) {
		for _, path := range []string{"/ui/v1/rbac/users", "/ui/v1/rbac/groups"} {
			p := getRBACPage(t, srv.URL, adminClient, path, url.Values{"sort": {"id"}})
			assert.False(t, p.Result, "%s must refuse sort=id", path)
		}
	})

	t.Run("groups sort by member count", func(t *testing.T) {
		p := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/groups", url.Values{
			"q": {prefix}, "sort": {"user_count"}, "order": {"desc"},
		})
		require.True(t, p.Result, p.Errors)
		require.Equal(t, 4, p.Data.Total)
		assert.Equal(t, prefix+"-big", p.Data.Items[0].Name)
		assert.Equal(t, 2, p.Data.Items[0].UserCount)
	})

	t.Run("group search treats LIKE wildcards literally", func(t *testing.T) {
		p := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/groups", url.Values{"q": {prefix + "-g_x"}})
		require.True(t, p.Result, p.Errors)
		require.Len(t, p.Data.Items, 1)
		assert.Equal(t, prefix+"-g_x", p.Data.Items[0].Name)
	})

	t.Run("simple lists page for someone who can grant", func(t *testing.T) {
		users := getRBACPage(t, srv.URL, memberClient, "/ui/v1/rbac/simple-users", url.Values{"q": {prefix}, "limit": {"1"}})
		require.True(t, users.Result, users.Errors)
		assert.Equal(t, 3, users.Data.Total)
		assert.Len(t, users.Data.Items, 1)

		groups := getRBACPage(t, srv.URL, memberClient, "/ui/v1/rbac/simple-groups", url.Values{"q": {prefix}})
		require.True(t, groups.Result, groups.Errors)
		assert.Equal(t, 4, groups.Data.Total)
	})

	t.Run("a full name finds the user", func(t *testing.T) {
		ss, ok := s.(*pgstore.Store)
		require.True(t, ok)
		_, err := ss.Pool().Exec(context.Background(),
			`UPDATE users SET first_name = $1, last_name = $2 WHERE id = $3`, prefix+"Alice", "Smith", member.ID)
		require.NoError(t, err)

		for _, path := range []string{"/ui/v1/rbac/users", "/ui/v1/rbac/simple-users"} {
			p := getRBACPage(t, srv.URL, adminClient, path, url.Values{"q": {prefix + "Alice Smith"}})
			require.True(t, p.Result, p.Errors)
			require.Len(t, p.Data.Items, 1, path)
			assert.Equal(t, memberName, p.Data.Items[0].Username, path)
		}
	})

	t.Run("only the admin list searches group names", func(t *testing.T) {
		p := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/users", url.Values{"q": {prefix + "-big"}})
		require.True(t, p.Result, p.Errors)
		var names []string
		for _, it := range p.Data.Items {
			names = append(names, it.Username)
		}
		assert.ElementsMatch(t, []string{prefix + "-a", prefix + "-b"}, names)

		open := getRBACPage(t, srv.URL, memberClient, "/ui/v1/rbac/simple-users", url.Values{"q": {prefix + "-big"}})
		require.True(t, open.Result, open.Errors)
		assert.Zero(t, open.Data.Total, "membership must not be inferable from the open list")
	})

	t.Run("open lists cannot be ordered by what they do not show", func(t *testing.T) {
		for path, key := range map[string]string{
			"/ui/v1/rbac/simple-users?sort=last_login":  "last_login",
			"/ui/v1/rbac/simple-users?sort=is_active":   "is_active",
			"/ui/v1/rbac/simple-groups?sort=user_count": "user_count",
		} {
			resp, err := memberClient.Get(srv.URL + path)
			require.NoError(t, err)
			body := readAndClose(t, resp)
			var p rbacPage
			require.NoError(t, json.Unmarshal(body, &p), body)
			assert.False(t, p.Result, "%s must be refused for a non-admin: %s", key, body)
		}
	})

	t.Run("group members page, and exclude_group leaves members out of the user list", func(t *testing.T) {
		path := "/ui/v1/rbac/groups/" + prefix + "-big/members"
		var seen []string
		for offset := 0; offset < 2; offset++ {
			p := getRBACPage(t, srv.URL, adminClient, path, url.Values{"limit": {"1"}, "offset": {itoa(offset)}})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 2, p.Data.Total)
			for _, it := range p.Data.Items {
				seen = append(seen, it.Username)
			}
		}
		assert.ElementsMatch(t, []string{prefix + "-a", prefix + "-b"}, seen)

		rest := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/users", url.Values{
			"q": {prefix}, "exclude_group": {prefix + "-big"},
		})
		require.True(t, rest.Result, rest.Errors)
		require.Len(t, rest.Data.Items, 1)
		assert.Equal(t, prefix+"-c", rest.Data.Items[0].Username)

		missing := getRBACPage(t, srv.URL, adminClient, "/ui/v1/rbac/groups/no-such-group/members", url.Values{})
		assert.False(t, missing.Result)
		assert.Contains(t, missing.Errors, "group not found")
	})

	t.Run("group members are not open to a member", func(t *testing.T) {
		resp, err := memberClient.Get(srv.URL + "/ui/v1/rbac/groups/" + prefix + "-big/members")
		require.NoError(t, err)
		body := readAndClose(t, resp)
		assert.Equal(t, http.StatusForbidden, resp.StatusCode, body)
	})

	t.Run("invalid parameters fail inside the envelope", func(t *testing.T) {
		for path, q := range map[string]url.Values{
			"/ui/v1/rbac/users":         {"sort": {"password_hash"}},
			"/ui/v1/rbac/groups":        {"sort": {"members"}},
			"/ui/v1/rbac/simple-users":  {"limit": {"-1"}},
			"/ui/v1/rbac/simple-groups": {"order": {"up"}},
		} {
			p := getRBACPage(t, srv.URL, adminClient, path, q)
			assert.False(t, p.Result, path)
			assert.NotEmpty(t, p.Errors, path)
		}
	})
}

func TestRBACGroupMembers_ProviderNeedsReadUser(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	providerUserID := testutil.UniqueProviderID(t)
	person, err := s.CreateUser(ctx, store.CreateUserParams{
		Username: testutil.UniqueUsername(t), Provider: "github", ProviderUserID: &providerUserID, ProviderLogin: "octo-cat", IsActive: true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, person.ID) })
	group := testutil.UniqueSlug(t, "grp")
	testutil.AddUserToGroup(t, s, person.ID, testutil.CreateGroup(t, s, group))
	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))

	member := func(perms ...string) map[string]any {
		reader := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, s.GrantGlobalRoleToUser(ctx, reader.ID, customRole(t, s, rbac.RoleKindGlobal, perms...).Slug))
		client := newCookieClient(t)
		loginAsUser(t, srv, client, reader.Username, "p@ssword12")
		resp, err := client.Get(srv.URL + "/ui/v1/rbac/groups/" + group + "/members")
		require.NoError(t, err)
		body := readAndClose(t, resp)
		var page struct {
			Data struct {
				Items []map[string]any `json:"items"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &page), body)
		require.Len(t, page.Data.Items, 1, body)
		assert.Equal(t, person.Username, page.Data.Items[0]["username"])
		return page.Data.Items[0]
	}

	hidden := member(rbac.PermGlobalReadGroup)
	assert.NotContains(t, hidden, "provider")
	assert.NotContains(t, hidden, "provider_login")

	shown := member(rbac.PermGlobalReadGroup, rbac.PermGlobalReadUser)
	assert.Equal(t, "github", shown["provider"])
	assert.Equal(t, "octo-cat", shown["provider_login"])
}
