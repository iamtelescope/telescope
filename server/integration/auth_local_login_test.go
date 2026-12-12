package integration

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

func buildLocalLoginRouter(t *testing.T, s store.Store, secret string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authHandler := testutil.NewAuthHandler(t, s)
	authHandler.SetLocalLoginPath(secret)
	authHandler.SetProviderUX(true, nil, "github")

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	usersHandler := usershandler.NewHandler(usersSvc, s)
	rbacHandler := rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil)
	uiHandler := testutil.NewUIHandler(t)
	configHandler := testutil.NewConfigHandler(t)
	apiTokensHandler := testutil.NewAPITokensHandler(t, s)
	connsHandler := testutil.NewConnectionsHandler(t, s)
	srcHandler := testutil.NewSourcesHandler(t, s)
	svHandler := testutil.NewSavedViewsHandler(t, s)
	srvHandler := testutil.NewServicesHandler(t, s)
	return web.NewRouter(testutil.SilentLogger(), "", nil, s, authHandler, nil, nil, uiHandler,
		usersHandler, rbacHandler, configHandler, apiTokensHandler,
		connsHandler, srcHandler, svHandler, srvHandler, nil, nil)
}

func TestAuth_LocalLoginBypass_HappyPath(t *testing.T) {
	s := requireStore(t)

	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "abc123secret")
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/login/abc123secret")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	html := string(body)

	assert.Contains(t, html, `name="username"`,
		"login form must render at /login/<secret>")

	assert.NotContains(t, html, "github_submit\").click()",
		"force_auth_provider script must be suppressed on the bypass URL")
}

func TestAuth_LocalLoginBypass_ForceProviderStillFiresOnPlainLogin(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "abc123secret")
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "github_submit\").click()",
		"plain /login must still auto-click GitHub when force_auth_provider is on")
}

func TestAuth_LocalLoginBypass_SecretMismatchRedirectsToLogin(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "real-secret")
	srv, client := testutil.NewServer(t, engine)

	for _, supplied := range []string{"wrong-secret", "", "real-secret-with-suffix"} {
		path := "/login/" + supplied
		if supplied == "" {
			continue
		}
		resp, err := client.Get(srv.URL + path)
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusSeeOther, resp.StatusCode,
			"wrong secret %q must 303 /login", supplied)
		assert.Equal(t, "/login", resp.Header.Get("Location"),
			"wrong secret must redirect to /login, not the bypass URL")
	}
}

func TestAuth_LocalLoginBypass_DisabledWhenSecretEmpty(t *testing.T) {
	s := requireStore(t)
	_ = testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "")
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/login/anything-at-all")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"),
		"empty secret config must reject all bypass attempts")
}

func TestAuth_LocalLoginBypass_NoUsersRedirectsToSignup(t *testing.T) {
	s := requireStore(t)
	testutil.TruncateAll(t, s)

	engine := buildLocalLoginRouter(t, s, "real-secret")
	srv, client := testutil.NewServer(t, engine)

	resp, err := client.Get(srv.URL + "/login/real-secret")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, "/signup", resp.Header.Get("Location"),
		"zero-users state must route to /signup even on the bypass URL")
}

func TestAuth_LocalLoginBypass_LoggedInRedirectsHome(t *testing.T) {
	s := requireStore(t)
	username := testutil.UniqueUsername(t)
	_ = testutil.CreateLocalUser(t, s, username, "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "real-secret")
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	loginAsUser(t, srv, client, username, "p@ssword12")

	resp, err := client.Get(srv.URL + "/login/real-secret")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"),
		"logged-in user hitting bypass URL must redirect to the post-auth landing")
}

func TestAuth_LocalLoginBypass_PostSubmitsLogin(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "real-secret")
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	csrf := testutil.EnsureCSRFToken(t, srv, client)
	form := url.Values{
		"username":         {user.Username},
		"password":         {"p@ssword12"},
		auth.CSRFFormField: {csrf},
	}
	req, err := http.NewRequest(http.MethodPost,
		srv.URL+"/login/real-secret",
		strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode,
		"valid POST to bypass URL must complete the login")
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))
}

func TestAuth_LocalLoginBypass_PostSecretMismatchStillRedirects(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildLocalLoginRouter(t, s, "real-secret")
	srv, _ := testutil.NewServer(t, engine)

	client := newCookieClient(t)
	csrf := testutil.EnsureCSRFToken(t, srv, client)
	form := url.Values{
		"username":         {user.Username},
		"password":         {"p@ssword12"},
		auth.CSRFFormField: {csrf},
	}
	req, err := http.NewRequest(http.MethodPost,
		srv.URL+"/login/wrong-secret",
		strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, "/login", resp.Header.Get("Location"))
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"wrong secret must NOT issue a session cookie even with valid creds")
}
