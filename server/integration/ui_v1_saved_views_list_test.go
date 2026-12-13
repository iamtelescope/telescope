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

func TestUIv1SavedViews_ListPage(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	prefix := "v" + testutil.UniqueProviderID(t)[:10]

	aliceName := testutil.UniqueUsername(t)
	alice := testutil.CreateLocalUser(t, s, aliceName, "p@ssword12")
	bob := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	src := testutil.CreateSource(t, s, "docker", prefix+"-src", nil)
	testutil.GrantSourceRoleToUserFixture(t, s, src, alice.ID, "tlsc-viewer")

	create := func(userID int64, name, scope string, shared bool, query string) {
		p := savedViewParams(src, userID, name, scope)
		p.Shared = shared
		p.Data = json.RawMessage(`{"query":"` + query + `"}`)
		_, err := s.CreateSavedView(ctx, p)
		require.NoError(t, err)
	}
	create(alice.ID, "b-mine", "personal", false, "level = error")
	create(alice.ID, "a-mine", "personal", false, "service = api")
	create(bob.ID, "of-source", "source", false, "x")
	create(bob.ID, "shared_one", "personal", true, "x")
	create(bob.ID, "sharedXone", "personal", true, "x")
	create(bob.ID, "bob-private", "personal", false, "level = error")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	client := newCookieClient(t)
	loginAsUser(t, srv, client, aliceName, "p@ssword12")

	list := func(q url.Values) (names []string, total int) {
		resp, err := client.Get(srv.URL + "/ui/v1/sources/" + prefix + "-src/saved-views?" + q.Encode())
		require.NoError(t, err)
		body := readAndClose(t, resp)
		require.Equal(t, http.StatusOK, resp.StatusCode, body)
		var env struct {
			Result bool `json:"result"`
			Data   struct {
				Items []uiSavedView `json:"items"`
				Total int           `json:"total"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &env), body)
		require.True(t, env.Result, body)
		for _, v := range env.Data.Items {
			names = append(names, v.Name)
		}
		return names, env.Data.Total
	}

	t.Run("own first, then the source's, then shared; pages cover it once", func(t *testing.T) {
		var paged []string
		for offset := 0; offset < 6; offset += 2 {
			names, total := list(url.Values{"limit": {"2"}, "offset": {itoa(offset)}})
			assert.Equal(t, 5, total, "bob's private view is neither listed nor counted")
			paged = append(paged, names...)
		}
		assert.Equal(t, []string{"a-mine", "b-mine", "of-source", "shared_one", "sharedXone"}, paged)
	})

	t.Run("search reaches the query a view restores", func(t *testing.T) {
		names, total := list(url.Values{"q": {"level = error"}})
		assert.Equal(t, []string{"b-mine"}, names)
		assert.Equal(t, 1, total, "the matching private view of another user stays out")
	})

	t.Run("search treats LIKE wildcards literally", func(t *testing.T) {
		names, _ := list(url.Values{"q": {"shared_one"}})
		assert.Equal(t, []string{"shared_one"}, names)
	})
}

func TestUIv1SavedViews_YearOneIsATimeNotAnOmission(t *testing.T) {
	s := requireStore(t)
	prefix := "y" + testutil.UniqueProviderID(t)[:10]
	name := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, name, "p@ssword12")
	src := testutil.CreateSource(t, s, "docker", prefix+"-src", nil)
	testutil.GrantSourceRoleToUserFixture(t, s, src, user.ID, "tlsc-viewer")

	srv, _ := testutil.NewServer(t, testutil.NewRouter(t, s))
	client := newCookieClient(t)
	loginAsUser(t, srv, client, name, "p@ssword12")

	resp, err := postJSON(t, srv, client, "/ui/v1/sources/"+prefix+"-src/saved-views", map[string]any{
		"scope": "personal",
		"name":  "year one",
		"data":  map[string]any{"from": int64(-62135596800000), "to": "now"},
	})
	require.NoError(t, err)
	body := readAndClose(t, resp)
	require.Equal(t, http.StatusOK, resp.StatusCode, body)
	var env struct {
		Validation struct {
			Result bool              `json:"result"`
			Fields map[string]string `json:"fields"`
		} `json:"validation"`
	}
	require.NoError(t, json.Unmarshal(body, &env), body)
	assert.False(t, env.Validation.Result, "an explicit 0001-01-01 is refused, not saved as an omitted start: %s", body)
	assert.Equal(t, "Expected a time between 1970-01-01 and 2262-01-01.", env.Validation.Fields["data.from"])
}
