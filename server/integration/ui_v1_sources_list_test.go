package integration

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/testutil/testdb"
)

type uiSourcesPage struct {
	Result bool     `json:"result"`
	Errors []string `json:"errors"`
	Data   struct {
		Items []struct {
			Slug       string `json:"slug"`
			Connection *struct {
				Slug string `json:"slug"`
				Name string `json:"name"`
			} `json:"connection"`
			Permissions []string `json:"permissions"`
		} `json:"items"`
		Total int `json:"total"`
	} `json:"data"`
}

func (p uiSourcesPage) slugs() []string {
	out := make([]string, 0, len(p.Data.Items))
	for _, it := range p.Data.Items {
		out = append(out, it.Slug)
	}
	return out
}

func getSourcesPage(t *testing.T, srvURL string, client *http.Client, q url.Values) uiSourcesPage {
	t.Helper()
	resp, err := client.Get(srvURL + "/ui/v1/sources?" + q.Encode())
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var page uiSourcesPage
	require.NoError(t, json.Unmarshal(body, &page), body)
	return page
}

func TestUIv1Sources_ListPage(t *testing.T) {
	s := requireStore(t)
	prefix := "t" + testutil.UniqueProviderID(t)[:10]

	adminName := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminName, "p@ssword12")
	userName := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, userName, "p@ssword12")
	groupID := testutil.CreateGroup(t, s, testutil.UniqueGroupName(t))
	testutil.AddUserToGroup(t, s, user.ID, groupID)

	readableConn := testutil.CreateConnection(t, s, "clickhouse", prefix+"-conn-readable", validClickhouseData)
	hiddenConn := testutil.CreateConnection(t, s, "clickhouse", prefix+"-conn-hidden", validClickhouseData)
	testutil.GrantConnectionRoleToUserFixture(t, s, readableConn, user.ID, "tlsc-viewer")

	alpha := testutil.CreateSource(t, s, "clickhouse", prefix+"-alpha", &readableConn)
	beta := testutil.CreateSource(t, s, "clickhouse", prefix+"-beta", &hiddenConn)
	_ = testutil.CreateSource(t, s, "docker", prefix+"-gamma", nil)
	underscore := testutil.CreateSource(t, s, "docker", prefix+"-a-b", nil)
	testdb.New(t, s).Exec(`UPDATE sources SET name = ? WHERE id = ?`, prefix+"-a_b", underscore)
	_ = testutil.CreateSource(t, s, "docker", prefix+"-axb", nil)

	testutil.GrantSourceRoleToUserFixture(t, s, alpha, user.ID, "tlsc-viewer")
	testutil.GrantSourceRoleToUserFixture(t, s, beta, user.ID, "tlsc-user")
	require.NoError(t, s.GrantSourceRoleToGroup(context.Background(), underscore, groupID, "tlsc-viewer"))

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")
	member := newCookieClient(t)
	loginAsUser(t, srv, member, userName, "p@ssword12")

	t.Run("pages cover the whole set exactly once", func(t *testing.T) {
		all := getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix}, "sort": {"slug"}, "limit": {"200"}})
		require.True(t, all.Result, all.Errors)
		require.Equal(t, 5, all.Data.Total)
		require.Len(t, all.Data.Items, 5)

		var paged []string
		for offset := 0; offset < 6; offset += 2 {
			p := getSourcesPage(t, srv.URL, admin, url.Values{
				"q": {prefix}, "sort": {"slug"}, "limit": {"2"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 5, p.Data.Total)
			paged = append(paged, p.slugs()...)
		}
		assert.Equal(t, all.slugs(), paged)

		desc := getSourcesPage(t, srv.URL, admin, url.Values{
			"q": {prefix}, "sort": {"slug"}, "order": {"desc"}, "limit": {"200"},
		})
		reversed := append([]string(nil), all.slugs()...)
		for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
			reversed[i], reversed[j] = reversed[j], reversed[i]
		}
		assert.Equal(t, reversed, desc.slugs())
	})

	t.Run("offset past the end keeps the total", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix}, "offset": {"100"}})
		require.True(t, p.Result, p.Errors)
		assert.Empty(t, p.Data.Items)
		assert.Equal(t, 5, p.Data.Total)
	})

	t.Run("search treats LIKE wildcards literally", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix + "-a_b"}})
		assert.Equal(t, []string{prefix + "-a-b"}, p.slugs())

		p = getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix + "-a%"}})
		assert.Empty(t, p.slugs())
		assert.Equal(t, 0, p.Data.Total)

		p = getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix + `-a\`}})
		assert.Empty(t, p.slugs())
	})

	t.Run("search is case-insensitive", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {"-ALPHA"}, "limit": {"200"}})
		assert.Contains(t, p.slugs(), prefix+"-alpha")
	})

	t.Run("non-admin sees only what is granted, directly or via a group", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, member, url.Values{"q": {prefix}, "sort": {"slug"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, 3, p.Data.Total)
		assert.ElementsMatch(t, []string{prefix + "-alpha", prefix + "-beta", prefix + "-a-b"}, p.slugs())
	})

	t.Run("visibility is applied before the page window and count", func(t *testing.T) {
		var slugs []string
		for offset := 0; offset < 4; offset++ {
			p := getSourcesPage(t, srv.URL, member, url.Values{
				"q": {prefix}, "sort": {"slug"}, "limit": {"1"}, "offset": {itoa(offset)},
			})
			require.True(t, p.Result, p.Errors)
			assert.Equal(t, 3, p.Data.Total)
			if offset < 3 {
				require.Len(t, p.Data.Items, 1)
			} else {
				assert.Empty(t, p.Data.Items)
			}
			slugs = append(slugs, p.slugs()...)
		}
		assert.ElementsMatch(t, []string{prefix + "-a-b", prefix + "-alpha", prefix + "-beta"}, slugs)
	})

	t.Run("access=use narrows to queryable sources", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, member, url.Values{"q": {prefix}, "access": {"use"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, 1, p.Data.Total)
		assert.Equal(t, []string{prefix + "-beta"}, p.slugs())
	})

	t.Run("connection is named only when the caller can read it", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, member, url.Values{"q": {prefix}})
		byslug := map[string]int{}
		for i, it := range p.Data.Items {
			byslug[it.Slug] = i
		}
		a := p.Data.Items[byslug[prefix+"-alpha"]]
		require.NotNil(t, a.Connection)
		assert.Equal(t, prefix+"-conn-readable", a.Connection.Slug)
		assert.Nil(t, p.Data.Items[byslug[prefix+"-beta"]].Connection)
	})

	t.Run("every sort key is accepted", func(t *testing.T) {
		for _, key := range []string{"name", "slug", "kind", "type", "connection", "description", "created_at", "updated_at"} {
			p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix}, "sort": {key}, "order": {"desc"}})
			require.True(t, p.Result, "%s: %v", key, p.Errors)
			assert.Equal(t, 5, p.Data.Total, key)
		}
	})

	t.Run("the sort by connection shows nothing of a connection the caller cannot read", func(t *testing.T) {
		p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {prefix}, "sort": {"connection"}, "limit": {"200"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, []string{prefix + "-beta", prefix + "-alpha"}, p.slugs()[3:], "by the name of the connection")

		p = getSourcesPage(t, srv.URL, member, url.Values{"q": {prefix}, "sort": {"connection"}})
		require.True(t, p.Result, p.Errors)
		assert.Equal(t, []string{prefix + "-beta", prefix + "-a-b", prefix + "-alpha"}, p.slugs(),
			"the hidden connection sorts as no connection")
	})

	t.Run("invalid parameters fail inside the envelope", func(t *testing.T) {
		for _, q := range []url.Values{
			{"sort": {"columns"}},
			{"sort": {"name; DROP TABLE sources"}},
			{"limit": {"-1"}},
			{"offset": {"x"}},
			{"order": {"up"}},
			{"access": {"admin"}},
		} {
			p := getSourcesPage(t, srv.URL, admin, q)
			assert.False(t, p.Result, q.Encode())
			assert.NotEmpty(t, p.Errors, q.Encode())
		}
	})
}

func itoa(n int) string { return testutil.Itoa(n) }

func TestUIv1Sources_ListPage_SearchRanksExactMatchesFirst(t *testing.T) {
	s := requireStore(t)
	prefix := "r" + testutil.UniqueProviderID(t)[:10]

	adminName := testutil.UniqueUsername(t)
	_ = testutil.CreateAdminUser(t, s, adminName, "p@ssword12")

	exact := prefix + "-logs"
	startsWith := prefix + "-logs-archive"
	contains := "x" + prefix + "-logs"
	for _, slug := range []string{exact, startsWith, contains} {
		_ = testutil.CreateSource(t, s, "docker", slug, nil)
	}

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	admin := newCookieClient(t)
	loginAsUser(t, srv, admin, adminName, "p@ssword12")

	p := getSourcesPage(t, srv.URL, admin, url.Values{"q": {exact}, "sort": {"slug"}, "order": {"desc"}})
	require.True(t, p.Result, p.Errors)
	assert.Equal(t, []string{exact, startsWith, contains}, p.slugs(),
		"rank beats the chosen order; the order applies within a rank")

	first := getSourcesPage(t, srv.URL, admin, url.Values{"q": {exact}, "limit": {"1"}})
	assert.Equal(t, []string{exact}, first.slugs(), "an exact match is reachable on the first page whatever the limit")
	assert.Equal(t, 3, first.Data.Total)

	upper := getSourcesPage(t, srv.URL, admin, url.Values{"q": {strings.ToUpper(exact)}, "limit": {"1"}})
	assert.Equal(t, []string{exact}, upper.slugs(), "exact means case-insensitively exact")
}
