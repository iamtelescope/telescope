package integration

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	githubauth "github.com/iamtelescope/telescope/internal/auth/github"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

const testBasePath = "/telescope"

func buildBasePathRouter(t *testing.T, s store.Store, basePath string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	authHandler, err := auth.NewHandler(s, testutil.AuditRecorder(), testutil.SilentLogger(),
		auth.CookieConfig{Secure: false, BasePath: basePath})
	require.NoError(t, err)
	authHandler.SetBasePath(basePath)

	uiHandler := testutil.NewUIHandler(t)
	uiHandler.SetBasePath(basePath)

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	return web.NewRouter(testutil.SilentLogger(), basePath, nil, s, authHandler, nil, nil, uiHandler,
		usershandler.NewHandler(usersSvc, s),
		rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil),
		testutil.NewConfigHandler(t), testutil.NewAPITokensHandler(t, s),
		testutil.NewConnectionsHandler(t, s), testutil.NewSourcesHandler(t, s),
		testutil.NewSavedViewsHandler(t, s), testutil.NewServicesHandler(t, s), nil, nil)
}

func TestBasePath_UnauthedHTMLRedirectsThroughPrefix(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/sources", nil)
	req.Header.Set("Accept", "text/html")
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	loc, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, testBasePath+"/login", loc.Path)
	assert.Equal(t, testBasePath+"/sources", loc.Query().Get("next"),
		"next must be the address the BROWSER is on, not the stripped path the router saw")
}

func TestBasePath_LoginPageURLsCarryThePrefix(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))

	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	assert.Contains(t, string(body), `action="/telescope/login"`)
	assert.Contains(t, string(body), `src="/telescope/auth/assets/site-mark-dark.svg"`)
	assert.Contains(t, string(body), `href="/telescope/auth/assets/favicon.svg"`)
}

func csrfPair(t *testing.T, ts *httptest.Server, client *http.Client) (string, *http.Cookie) {
	t.Helper()
	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()
	ck := testutil.FindCookie(resp, auth.CSRFCookieName)
	require.NotNil(t, ck, "GET /login must set a CSRF cookie")
	return ck.Value, ck
}

func postForm(t *testing.T, ts *httptest.Server, client *http.Client, path string, form url.Values, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	return resp
}

func TestBasePath_LoginRedirectsToPrefixedNext(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	csrf, csrfCookie := csrfPair(t, ts, client)
	resp := postForm(t, ts, client, "/login", url.Values{
		"username": {username},
		"password": {"p@ssword12"},
		"_csrf":    {csrf},
		"next":     {testBasePath + "/sources"},
	}, csrfCookie)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, testBasePath+"/sources", resp.Header.Get("Location"))

	sess := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, sess)
	assert.Equal(t, testBasePath, sess.Path,
		"Path=/telescope matches /telescope and /telescope/...; a trailing slash would miss /telescope itself")
}

func TestBasePath_RejectedNextFallsBackToPrefixedRoot(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	csrf, csrfCookie := csrfPair(t, ts, client)
	resp := postForm(t, ts, client, "/login", url.Values{
		"username": {username},
		"password": {"p@ssword12"},
		"_csrf":    {csrf},
		"next":     {"https://evil.example.com/steal"},
	}, csrfCookie)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, testBasePath+"/", resp.Header.Get("Location"),
		"an off-site next must fall back to the app root as the browser sees it")
}

func TestBasePath_SPAIndexCarriesBaseTag(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	user := testutil.CreateLocalUser(t, s, username, "p@ssword12")
	sess := testutil.IssueSession(t, s, user.ID)

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/sources", nil)
	require.NoError(t, err)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sess.ID})
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	assert.Contains(t, string(body), `<base href="/telescope/">`)
	assert.Contains(t, string(body), `window.__TELESCOPE_BASE__="/telescope";`)
}

func TestBasePath_GitHubStateCookieScopedToBrowserCallbackPath(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouterWith(t, s, stub, githubRouterOpts{basePath: testBasePath})
	ts, client := testutil.NewServer(t, engine)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Get(ts.URL + "/login/github")
	require.NoError(t, err)
	defer resp.Body.Close()

	cookie := testutil.FindCookie(resp, githubauth.StateCookieName)
	require.NotNil(t, cookie, "the OAuth start must set a state cookie")
	assert.Equal(t, testBasePath+"/login/github", cookie.Path,
		"scoped to the callback path the BROWSER uses; without the prefix the cookie "+
			"is never sent back and every login fails with \"oauth state expired\"")
}

func TestBasePath_GitHubCallbackCompletesBehindPrefix(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	providerUserID := uniqueGitHubUserID()
	username := testutil.UniqueUsername(t)
	stub.profileJSON = fmt.Sprintf(`{"id": %s, "login": %q, "name": "Alice"}`, providerUserID, username)

	engine := buildGitHubRouterWith(t, s, stub, githubRouterOpts{basePath: testBasePath})
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "test-state-value")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=test-code&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, testBasePath+"/", resp.Header.Get("Location"),
		"post-auth landing must go through the prefix")

	created, err := s.GetUserByProvider(t.Context(), "github", providerUserID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(t.Context(), created.ID) })
}

func TestBasePath_RootDeploymentUnchanged(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, ""))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/sources", nil)
	req.Header.Set("Accept", "text/html")
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	loc, err := url.Parse(resp.Header.Get("Location"))
	require.NoError(t, err)
	assert.Equal(t, "/login", loc.Path)
	assert.Equal(t, "/sources", loc.Query().Get("next"))
}

// The reverse-proxy documentation promises Path=/telescope on the session and
// CSRF cookies so a Telescope at a subpath does not hand them to whatever else
// is served from the same host. CookieConfig carried the base path but nothing
// ever filled it in, so both cookies went out scoped to the root.
func TestBasePath_CookiesAreScopedToThePrefix(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	ts, client := testutil.NewServer(t, buildBasePathRouter(t, s, testBasePath))
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	// The prefix is stripped by the reverse proxy, so the server's own routes
	// live at the root; only the URLs and cookie paths it emits carry it. A
	// browser sends those cookies back because it addresses the proxy, at
	// /telescope/... -- there is no proxy here, so the cookie is replayed by
	// hand rather than through a jar, whose path matching would (correctly)
	// refuse to send a /telescope cookie to /login.
	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	resp.Body.Close()

	csrfCookie := testutil.FindCookie(resp, auth.CSRFCookieName)
	require.NotNil(t, csrfCookie, "GET /login must issue a CSRF cookie")
	assert.Equal(t, testBasePath, csrfCookie.Path,
		"the CSRF cookie must be scoped to the prefix, not the host root")

	form := url.Values{
		"username":         {user.Username},
		"password":         {"p@ssword12"},
		auth.CSRFFormField: {csrfCookie.Value},
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/login",
		strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: auth.CSRFCookieName, Value: csrfCookie.Value})
	resp, err = client.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	sessionCookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, sessionCookie, "a successful login must issue a session cookie")
	assert.Equal(t, testBasePath, sessionCookie.Path,
		"the session cookie must not be sent to sibling applications on the same host")
}
