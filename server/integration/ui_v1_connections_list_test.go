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
	"github.com/iamtelescope/telescope/internal/testutil/testdb"
)

type uiConnectionsPage struct {
	Result bool     `json:"result"`
	Errors []string `json:"errors"`
	Data   struct {
		Items []struct {
			Slug        string   `json:"slug"`
			Kind        string   `json:"kind"`
			Permissions []string `json:"permissions"`
		} `json:"items"`
		Total int `json:"total"`
	} `json:"data"`
}

func (p uiConnectionsPage) slugs() []string {
	out := make([]string, 0, len(p.Data.Items))
	for _, it := range p.Data.Items {
		out = append(out, it.Slug)
	}
	return out
}

func getConnectionsPage(t *testing.T, srvURL string, client *http.Client, q url.Values) uiConnectionsPage {
	t.Helper()
	resp, err := client.Get(srvURL + "/ui/v1/connections?" + q.Encode())
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var page uiConnectionsPage
	require.NoError(t, json.Unmarshal(body, &page), body)
	return page
}

func TestUIv1Connections_ListPage(t *testing.T) {
	s := requireStore(t)
	prefix := "c" + testutil.UniqueProviderID(t)[:10]

	adminName := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	userName := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, userName, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	testutil.AddUserToGroup(t, s, user.ID, groupID)

	viewed := testutil.CreateConnection(t, s, "clickhouse", prefix+"-viewed", validClickhouseData)
	used := testutil.CreateConnection(t, s, "clickhouse", prefix+"-used", validClickhouseData)
	viaGroup := testutil.CreateConnection(t, s, "docker", prefix+"-a-b", `{}`)
	testdb.New(t, s).Exec(`UPDATE connections SET name = ? WHERE id = ?`, prefix+"-a_b", viaGroup)
	_ = testutil.CreateConnection(t, s, "docker", prefix+"-axb", `{}`)
	_ = testutil.CreateConnection(t, s, "docker", prefix+"-hidden", `{}`)

	testutil.GrantConnectionRoleToUserFixture(t, s, viewed, user.ID, "tlsc-viewer")
	testutil.GrantConnectionRoleToUserFixture(t, s, used, user.ID, "tlsc-user")
	require.NoError(t, s.GrantConnectionRoleToGroup(context.Background(), viaGroup, groupID, "tlsc-viewer"))

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")
	member := newCookieClient(t)
	loginAsUser(t, srv, member, userName, "p@ssword12")

	t.Run("pages cover the whole set exactly once", func(t *testing.T) {
		all := getConnectionsPage(t, srv.URL, admin, url.Values{"q": {prefix}, "sort": {"slug"}, "limit": {"200"}})
		require.True(t, all.Result, all.Errors)
		require.Equal(t, 5, all.Data.Total)

		var paged []string
		for offset := 0; offset < 6; offset += 2 {
			p := getConnectionsPage(t, srv.URL, admin, url.Values{
				"q": {prefix}, "sort": {"slug"}, "limit": {"2"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 5, p.Data.Total)
			paged = append(paged, p.slugs()...)
		}
		assert.Equal(t, all.slugs(), paged)
	})

	t.Run("every sort key is accepted", func(t *testing.T) {
		for _, key := range []string{"name", "slug", "kind", "description", "created_at", "updated_at"} {
			p := getConnectionsPage(t, srv.URL, admin, url.Values{"q": {prefix}, "sort": {key}, "order": {"desc"}})
			require.True(t, p.Result, "%s: %v", key, p.Errors)
			assert.Equal(t, 5, p.Data.Total, key)
		}
	})

	t.Run("kind narrows the set", func(t *testing.T) {
		p := getConnectionsPage(t, srv.URL, admin, url.Values{"q": {prefix}, "kind": {"docker"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, 3, p.Data.Total)
		for _, it := range p.Data.Items {
			assert.Equal(t, "docker", it.Kind)
		}
	})

	t.Run("search treats LIKE wildcards literally", func(t *testing.T) {
		p := getConnectionsPage(t, srv.URL, admin, url.Values{"q": {prefix + "-a_b"}})
		assert.Equal(t, []string{prefix + "-a-b"}, p.slugs())
	})

	t.Run("non-admin sees only what is granted, directly or via a group", func(t *testing.T) {
		var slugs []string
		for offset := 0; offset < 3; offset++ {
			p := getConnectionsPage(t, srv.URL, member, url.Values{
				"q": {prefix}, "sort": {"slug"}, "limit": {"1"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 3, p.Data.Total)
			slugs = append(slugs, p.slugs()...)
		}
		assert.ElementsMatch(t, []string{prefix + "-viewed", prefix + "-used", prefix + "-a-b"}, slugs)
	})

	t.Run("access=use narrows to usable connections", func(t *testing.T) {
		p := getConnectionsPage(t, srv.URL, member, url.Values{"q": {prefix}, "access": {"use"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, []string{prefix + "-used"}, p.slugs())
		assert.Contains(t, p.Data.Items[0].Permissions, "use")
	})

	t.Run("invalid parameters fail inside the envelope", func(t *testing.T) {
		for _, q := range []url.Values{
			{"sort": {"data"}},
			{"kind": {"mysql"}},
			{"access": {"grant"}},
			{"limit": {"-5"}},
		} {
			p := getConnectionsPage(t, srv.URL, admin, q)
			assert.False(t, p.Result, q.Encode())
			assert.NotEmpty(t, p.Errors, q.Encode())
		}
	})
}

func TestUIv1Sources_DetailNamesItsConnectionOnlyWhenReadable(t *testing.T) {
	s := requireStore(t)
	prefix := "d" + testutil.UniqueProviderID(t)[:10]

	userName := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, userName, "p@ssword12")

	readable := testutil.CreateConnection(t, s, "clickhouse", prefix+"-readable", validClickhouseData)
	hidden := testutil.CreateConnection(t, s, "clickhouse", prefix+"-hidden", validClickhouseData)
	testutil.GrantConnectionRoleToUserFixture(t, s, readable, user.ID, "tlsc-viewer")

	withReadable := testutil.CreateSource(t, s, "clickhouse", prefix+"-src-readable", &readable)
	withHidden := testutil.CreateSource(t, s, "clickhouse", prefix+"-src-hidden", &hidden)
	testutil.GrantSourceRoleToUserFixture(t, s, withReadable, user.ID, "tlsc-viewer")
	testutil.GrantSourceRoleToUserFixture(t, s, withHidden, user.ID, "tlsc-viewer")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	member := newCookieClient(t)
	loginAsUser(t, srv, member, userName, "p@ssword12")

	detail := func(slug string) map[string]any {
		resp, err := member.Get(srv.URL + "/ui/v1/sources/" + slug)
		require.NoError(t, err)
		body := readAndClose(t, resp)
		var env struct {
			Result bool           `json:"result"`
			Data   map[string]any `json:"data"`
		}
		require.NoError(t, json.Unmarshal([]byte(body), &env), body)
		require.True(t, env.Result, body)
		return env.Data
	}

	assert.Equal(t,
		map[string]any{"slug": prefix + "-readable", "name": prefix + "-readable"},
		detail(prefix + "-src-readable")["connection"])

	got := detail(prefix + "-src-hidden")
	assert.Nil(t, got["connection"], "an unreadable connection must not be named")
	assert.NotContains(t, got, "connection_id", "nor numbered: database keys stay inside the server")
}
