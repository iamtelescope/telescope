package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

type uiRoleBindingsPage struct {
	Result bool     `json:"result"`
	Errors []string `json:"errors"`
	Data   struct {
		Items []struct {
			User *struct {
				Username string `json:"username"`
			} `json:"user"`
			Group *struct {
				Name string `json:"name"`
			} `json:"group"`
			Role string `json:"role"`
		} `json:"items"`
		Total int `json:"total"`
	} `json:"data"`
}

func (p uiRoleBindingsPage) subjects() []string {
	out := make([]string, 0, len(p.Data.Items))
	for _, it := range p.Data.Items {
		switch {
		case it.User != nil:
			out = append(out, it.User.Username+":"+it.Role)
		case it.Group != nil:
			out = append(out, it.Group.Name+":"+it.Role)
		}
	}
	return out
}

func TestUIv1RoleBindings_ListPage(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	prefix := "b" + testutil.UniqueProviderID(t)[:10]

	adminName := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	outsiderName := testutil.UniqueUsername(t)
	outsider := testutil.CreateLocalUser(t, s, outsiderName, "p@ssword12")

	src := testutil.CreateSource(t, s, "docker", prefix+"-src", nil)
	conn := testutil.CreateConnection(t, s, "docker", prefix+"-conn", `{}`)

	alpha := testutil.CreateLocalUser(t, s, prefix+"-alpha", "p@ssword12")
	beta := testutil.CreateLocalUser(t, s, prefix+"-beta", "p@ssword12")
	group := testutil.CreateGroup(t, s, prefix+"-team")

	testutil.GrantSourceRoleToUserFixture(t, s, src, alpha.ID, "tlsc-viewer")
	testutil.GrantSourceRoleToUserFixture(t, s, src, alpha.ID, "tlsc-editor")
	testutil.GrantSourceRoleToUserFixture(t, s, src, beta.ID, "tlsc-owner")
	testutil.GrantSourceRoleToUserFixture(t, s, src, outsider.ID, "tlsc-viewer")
	require.NoError(t, s.GrantSourceRoleToGroup(ctx, src, group, "tlsc-user"))
	testutil.GrantConnectionRoleToUserFixture(t, s, conn, alpha.ID, "tlsc-viewer")
	require.NoError(t, s.GrantConnectionRoleToGroup(ctx, conn, group, "tlsc-editor"))

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")
	outsiderClient := newCookieClient(t)
	loginAsUser(t, srv, outsiderClient, outsiderName, "p@ssword12")

	get := func(client *http.Client, path string, q url.Values) uiRoleBindingsPage {
		t.Helper()
		resp, err := client.Get(srv.URL + path + "?" + q.Encode())
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, body)
		var p uiRoleBindingsPage
		require.NoError(t, json.Unmarshal(body, &p), body)
		return p
	}
	srcPath := "/ui/v1/sources/" + prefix + "-src/role-bindings"
	connPath := "/ui/v1/connections/" + prefix + "-conn/role-bindings"

	t.Run("subject splits users from groups", func(t *testing.T) {
		users := get(admin, srcPath, url.Values{"subject": {"user"}, "q": {prefix}})
		require.True(t, users.Result, users.Errors)
		assert.ElementsMatch(t,
			[]string{prefix + "-alpha:tlsc-viewer", prefix + "-alpha:tlsc-editor", prefix + "-beta:tlsc-owner"}, users.subjects())

		groups := get(admin, srcPath, url.Values{"subject": {"group"}})
		require.True(t, groups.Result, groups.Errors)
		assert.Equal(t, []string{prefix + "-team:tlsc-user"}, groups.subjects())
	})

	t.Run("pages cover the set exactly once", func(t *testing.T) {
		var paged []string
		for offset := 0; offset < 4; offset += 2 {
			p := get(admin, srcPath, url.Values{
				"subject": {"user"}, "q": {prefix}, "limit": {"2"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 3, p.Data.Total)
			paged = append(paged, p.subjects()...)
		}
		assert.Equal(t, []string{prefix + "-alpha:tlsc-editor", prefix + "-alpha:tlsc-viewer", prefix + "-beta:tlsc-owner"}, paged,
			"by name, then by role")
	})

	t.Run("sort by role", func(t *testing.T) {
		p := get(admin, srcPath, url.Values{"subject": {"user"}, "q": {prefix}, "sort": {"role"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, []string{prefix + "-alpha:tlsc-editor", prefix + "-beta:tlsc-owner", prefix + "-alpha:tlsc-viewer"}, p.subjects())
	})

	t.Run("search matches the role too", func(t *testing.T) {
		p := get(admin, srcPath, url.Values{"subject": {"user"}, "q": {"owner"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, []string{prefix + "-beta:tlsc-owner"}, p.subjects())
	})

	t.Run("connections page their bindings the same way", func(t *testing.T) {
		users := get(admin, connPath, url.Values{"subject": {"user"}})
		require.True(t, users.Result, users.Errors)
		assert.Contains(t, users.subjects(), prefix+"-alpha:tlsc-viewer")

		groups := get(admin, connPath, url.Values{"subject": {"group"}})
		require.True(t, groups.Result, groups.Errors)
		assert.Equal(t, []string{prefix + "-team:tlsc-editor"}, groups.subjects())
	})

	t.Run("a binding holder without grant cannot list", func(t *testing.T) {
		p := get(outsiderClient, srcPath, url.Values{"subject": {"user"}})
		assert.False(t, p.Result)
		assert.Contains(t, p.Errors, "source not found or you have no permission to read it")
		assert.Empty(t, p.Data.Items)
	})

	t.Run("without a subject every kind comes back", func(t *testing.T) {
		p := get(admin, srcPath, url.Values{"q": {prefix}})
		require.True(t, p.Result, p.Errors)
		assert.ElementsMatch(t, []string{
			prefix + "-alpha:tlsc-viewer", prefix + "-alpha:tlsc-editor", prefix + "-beta:tlsc-owner", prefix + "-team:tlsc-user",
		}, p.subjects())
	})

	t.Run("invalid parameters fail inside the envelope", func(t *testing.T) {
		for _, q := range []url.Values{
			{"subject": {"everyone"}},
			{"subject": {"user"}, "sort": {"username"}},
		} {
			p := get(admin, srcPath, q)
			assert.False(t, p.Result, q.Encode())
			assert.NotEmpty(t, p.Errors, q.Encode())
		}
	})
}
