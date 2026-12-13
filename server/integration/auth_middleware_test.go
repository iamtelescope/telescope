package integration

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestRequireAuth_BrowserGetRedirectsToLogin(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	req, err := http.NewRequest("GET", ts.URL+"/sources/foo", nil)
	require.NoError(t, err)
	req.Header.Set("Accept", "text/html")

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	loc := resp.Header.Get("Location")
	assert.Contains(t, loc, "/login?next=")
	assert.Contains(t, loc, "%2Fsources%2Ffoo")
}

func TestRequireAuth_APIPathReturns401JSON(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	req, err := http.NewRequest("GET", ts.URL+"/api/whatever", nil)
	require.NoError(t, err)

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
}

func TestRequireAuth_PublicPathsBypass(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	cases := []struct {
		path string
		ok   []int
	}{
		{"/login", []int{http.StatusOK, http.StatusSeeOther}},
		{"/signup", []int{http.StatusOK, http.StatusForbidden}},
		{"/healthz", []int{http.StatusOK}},
		{"/readyz", []int{http.StatusOK}},
		{"/static/", []int{http.StatusOK, http.StatusNotFound}},
		{"/favicon.ico", []int{http.StatusOK, http.StatusNotFound}},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			resp, err := client.Get(ts.URL + tc.path)
			require.NoError(t, err)
			resp.Body.Close()

			if loc := resp.Header.Get("Location"); loc != "" {
				assert.NotContains(t, loc, "/login?next=",
					"public path %s should not redirect to /login?next=", tc.path)
			}

			assert.Contains(t, tc.ok, resp.StatusCode,
				"public path %s expected one of %v, got %d", tc.path, tc.ok, resp.StatusCode)
		})
	}
}

func TestRequireAuth_LoginChildIsGated_NotABypass(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/admin/settings")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode,
		"/login/admin must hit RequireAuth, not bypass into the SPA")
	assert.Contains(t, resp.Header.Get("Location"), "/login?next=")
}

func TestSessionMiddleware_ValidCookieAuthenticates(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	got, err := client.Get(ts.URL + "/sources/anything")
	require.NoError(t, err)
	defer got.Body.Close()

	assert.Equal(t, http.StatusOK, got.StatusCode,
		"with a valid session cookie, /sources/* should pass through to the SPA fallback (200)")
	assert.Contains(t, got.Header.Get("Content-Type"), "text/html",
		"SPA fallback should be HTML")
}

func TestAuth_AuthenticatedUserOnLoginRedirected(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	for _, path := range []string{"/login", "/signup"} {
		t.Run(path, func(t *testing.T) {
			resp, err := client.Get(ts.URL + path)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusSeeOther, resp.StatusCode,
				"%s with valid session must redirect", path)
			assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"),
				"%s with valid session must redirect to the post-auth landing page", path)
		})
	}
}

func TestSessionMiddleware_StaleCookieIsCleared(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	value := base64.RawURLEncoding.EncodeToString(make([]byte, 32))
	staleCookie := &http.Cookie{
		Name:  auth.SessionCookieName,
		Value: value,
	}
	u, _ := url.Parse(ts.URL)
	client.Jar.SetCookies(u, []*http.Cookie{staleCookie})

	resp, err := client.Get(ts.URL + "/healthz")
	require.NoError(t, err)
	defer resp.Body.Close()

	cleared := false
	for _, c := range resp.Cookies() {
		if c.Name == auth.SessionCookieName && c.MaxAge < 0 {
			cleared = true
		}
	}
	assert.True(t, cleared, "stale session cookie should be cleared by middleware")
}
