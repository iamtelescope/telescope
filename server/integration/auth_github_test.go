package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"

	"github.com/iamtelescope/telescope/internal/auth"
	githubauth "github.com/iamtelescope/telescope/internal/auth/github"
	"github.com/iamtelescope/telescope/internal/common"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
	"github.com/iamtelescope/telescope/internal/web"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
)

type stubGitHub struct {
	server *httptest.Server

	profileJSON   string
	profileStatus int
	tokenStatus   int
	tokenBody     string
	orgState      map[string]string
	orgStatus     map[string]int

	exchangedCodes  []string
	profileFetched  int32
	orgChecksByName map[string]int32
}

func newStubGitHub(t *testing.T) *stubGitHub {
	t.Helper()
	s := &stubGitHub{
		profileStatus:   http.StatusOK,
		orgState:        map[string]string{},
		orgStatus:       map[string]int{},
		orgChecksByName: map[string]int32{},
	}
	mux := http.NewServeMux()

	mux.HandleFunc("/login/oauth/authorize", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		s.exchangedCodes = append(s.exchangedCodes, r.PostForm.Get("code"))

		status := s.tokenStatus
		if status == 0 {
			status = http.StatusOK
		}
		body := s.tokenBody
		if body == "" {
			body = "access_token=gho_test_token&token_type=bearer&scope=read:user"
		}
		w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})

	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer gho_test_token", r.Header.Get("Authorization"),
			"profile fetch must carry the exchanged token")
		w.WriteHeader(s.profileStatus)
		if s.profileStatus == http.StatusOK {
			_, _ = w.Write([]byte(s.profileJSON))
		}
	})

	mux.HandleFunc("/user/memberships/orgs/", func(w http.ResponseWriter, r *http.Request) {
		org := strings.TrimPrefix(r.URL.Path, "/user/memberships/orgs/")
		if status, ok := s.orgStatus[org]; ok {
			w.WriteHeader(status)
			return
		}
		state, ok := s.orgState[org]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"state": state})
	})

	s.server = httptest.NewServer(mux)
	t.Cleanup(s.server.Close)
	return s
}

type githubRouterOpts struct {
	orgs         []string
	defaultGroup string
	basePath     string
}

func buildGitHubRouter(t *testing.T, s store.Store, stub *stubGitHub, orgs []string) *gin.Engine {
	t.Helper()
	return buildGitHubRouterWith(t, s, stub, githubRouterOpts{orgs: orgs})
}

func buildGitHubRouterWith(t *testing.T, s store.Store, stub *stubGitHub, opts githubRouterOpts) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	authHandler, err := auth.NewHandler(s, testutil.AuditRecorder(), testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NoError(t, err)
	authHandler.SetProviderUX(true, nil, "")
	authHandler.SetBasePath(opts.basePath)

	gh := githubauth.NewHandler(githubauth.Config{
		Audit:         testutil.AuditRecorder(),
		ClientID:      "test-cid",
		ClientSecret:  "test-secret",
		Organizations: opts.orgs,
		DefaultGroup:  opts.defaultGroup,
		BasePath:      opts.basePath,
		RedirectURL:   "http://localhost/login/github/callback",
		Endpoint: oauth2.Endpoint{
			AuthURL:  stub.server.URL + "/login/oauth/authorize",
			TokenURL: stub.server.URL + "/login/oauth/access_token",
		},
		APIBaseURL: stub.server.URL,
	}, s, testutil.SilentLogger(), auth.CookieConfig{Secure: false})

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	usersHandler := usershandler.NewHandler(usersSvc, s)
	rbacHandler := rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil)
	uiHandler := testutil.NewUIHandler(t)
	configHandler := testutil.NewConfigHandler(t)
	apiTokensHandler := testutil.NewAPITokensHandler(t, s)
	connectionsHandler := testutil.NewConnectionsHandler(t, s)
	sourcesHandler := testutil.NewSourcesHandler(t, s)
	savedViewsHandler := testutil.NewSavedViewsHandler(t, s)
	servicesHandler := testutil.NewServicesHandler(t, s)
	return web.NewRouter(testutil.SilentLogger(), opts.basePath, nil, s, authHandler, gh, nil, uiHandler, usersHandler, rbacHandler, configHandler, apiTokensHandler, connectionsHandler, sourcesHandler, savedViewsHandler, servicesHandler, nil, nil)
}

func stateCookieValue(t *testing.T, ts *httptest.Server, client *http.Client, value string) string {
	t.Helper()
	u, _ := url.Parse(ts.URL + "/login/github")
	client.Jar.SetCookies(u, []*http.Cookie{{
		Name:  githubauth.StateCookieName,
		Value: value,
		Path:  "/login/github",
	}})
	return value
}

func TestGitHub_Disabled_Returns404(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	for _, path := range []string{"/login/github", "/login/github/callback"} {
		t.Run(path, func(t *testing.T) {
			req, _ := http.NewRequest("GET", ts.URL+path, nil)
			resp, err := client.Do(req)
			require.NoError(t, err)
			defer resp.Body.Close()

			assert.Equal(t, http.StatusNotFound, resp.StatusCode,
				"%s must return 404 when provider disabled (spec I/O matrix)", path)
			assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
			assert.Nil(t, testutil.FindCookie(resp, githubauth.StateCookieName),
				"%s must NOT issue a state cookie when provider disabled", path)
		})
	}
}

func TestGitHub_Start_SetsStateAndRedirectsToGitHub(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/github")
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	cookie := testutil.FindCookie(resp, githubauth.StateCookieName)
	require.NotNil(t, cookie, "state cookie must be set on the redirect response")
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, "/login/github", cookie.Path)
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
	assert.Greater(t, cookie.MaxAge, 0)

	loc := resp.Header.Get("Location")
	u, err := url.Parse(loc)
	require.NoError(t, err)
	assert.Contains(t, u.Path, "/login/oauth/authorize")
	assert.Equal(t, cookie.Value, u.Query().Get("state"),
		"state query param must equal the cookie value")
	assert.Equal(t, "test-cid", u.Query().Get("client_id"))
}

func TestGitHub_Callback_HappyPath_NewUser(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 42, "login": "alice", "name": "Alice Doe", "avatar_url": "https://avatars/x.png"}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "test-state-value")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=test-code&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))

	sessCookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, sessCookie, "session cookie must be set on successful login")
	assert.True(t, sessCookie.HttpOnly)
	assert.Greater(t, sessCookie.MaxAge, 0)

	stateCleared := testutil.FindCookie(resp, githubauth.StateCookieName)
	if stateCleared != nil {
		assert.Equal(t, -1, stateCleared.MaxAge,
			"state cookie must be cleared (Max-Age=-1) after a successful callback")
	}

	created, err := s.GetUserByProvider(context.Background(), "github", "42")
	require.NoError(t, err)
	assert.Equal(t, "alice", created.Username)
	assert.Equal(t, "Alice Doe", created.FirstName, "GitHub's single combined name lands whole in FirstName")
	assert.Equal(t, "", created.LastName)
	assert.Equal(t, "github", created.ProviderName())
	require.NotNil(t, created.ProviderUserID)
	assert.Equal(t, "42", *created.ProviderUserID)
	assert.Equal(t, "https://avatars/x.png", created.AvatarURL)
	assert.True(t, created.IsActive)
	assert.Nil(t, created.PasswordHash, "GitHub users have no password hash")
	assert.Equal(t, "alice", created.ProviderLogin)

	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
}

func TestGitHub_Callback_ReturningUser_UpdatesFields(t *testing.T) {
	s := requireStore(t)

	providerUserID := "777"
	avatar0 := "https://old/x.png"
	existing, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:       "bob-old",
		FirstName:      "Old Name",
		Provider:       "github",
		ProviderUserID: &providerUserID,
		IsActive:       true,
		AvatarURL:      avatar0,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), existing.ID) })

	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 777, "login": "bob-renamed", "name": "Bob New", "avatar_url": "https://new/x.png"}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	updated, err := s.GetUserByID(context.Background(), existing.ID)
	require.NoError(t, err)
	assert.Equal(t, existing.ID, updated.ID, "same row, not a new one")
	assert.Equal(t, "Bob New", updated.FirstName, "name refreshed from latest GitHub profile")
	assert.Equal(t, "https://new/x.png", updated.AvatarURL)
	require.NotNil(t, updated.LastLoginAt)
	assert.Equal(t, "bob-old", updated.Username)
	assert.Empty(t, existing.ProviderLogin)
	assert.Equal(t, "bob-renamed", updated.ProviderLogin)

	members := testutil.CreateGroup(t, s, "gh-"+testutil.UniqueProviderID(t))
	testutil.AddUserToGroup(t, s, existing.ID, members)
	listed, err := s.ListAllGroupMembers(context.Background(), members)
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, "github", listed[0].Provider)
	assert.Equal(t, "bob-renamed", listed[0].ProviderLogin)

	require.NoError(t, s.UpdateUserProviderProfile(context.Background(), existing.ID, "github", "bob-again", updated.FirstName, updated.LastName, updated.AvatarURL, time.Now()))
	again, err := s.GetUserByID(context.Background(), existing.ID)
	require.NoError(t, err)
	assert.Equal(t, updated.Etag, again.Etag)
}

func TestGitHub_Callback_ReturningUser_NoSessionRotation(t *testing.T) {
	s := requireStore(t)

	providerUserID := "888"
	existing, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:       "carla-" + testutil.UniqueProviderID(t),
		FirstName:      "Carla",
		Provider:       "github",
		ProviderUserID: &providerUserID,
		IsActive:       true,
		AvatarURL:      "https://old/x.png",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), existing.ID) })

	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 888, "login": "carla", "name": "Carla", "avatar_url": "https://new/x.png"}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	stateA := stateCookieValue(t, ts, client, "sA")
	respA, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=cA&state=%s", ts.URL, stateA))
	require.NoError(t, err)
	defer respA.Body.Close()
	require.Equal(t, http.StatusSeeOther, respA.StatusCode)
	sessA := testutil.FindCookie(respA, auth.SessionCookieName)
	require.NotNil(t, sessA, "first login must issue session A")

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(sessA.Value))
	require.NoError(t, err, "session A must exist after first login")
	t.Cleanup(func() { _ = s.DeleteSession(context.Background(), common.HashSecret(sessA.Value)) })

	stateB := stateCookieValue(t, ts, client, "sB")
	respB, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=cB&state=%s", ts.URL, stateB))
	require.NoError(t, err)
	defer respB.Body.Close()
	require.Equal(t, http.StatusSeeOther, respB.StatusCode)
	sessB := testutil.FindCookie(respB, auth.SessionCookieName)
	require.NotNil(t, sessB, "second login must issue session B")
	require.NotEqual(t, sessA.Value, sessB.Value, "second login must mint a NEW session id")
	t.Cleanup(func() { _ = s.DeleteSession(context.Background(), common.HashSecret(sessB.Value)) })

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(sessA.Value))
	require.NoError(t, err,
		"AC #4: returning login must NOT rotate the prior session — it stays valid")

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(sessB.Value))
	require.NoError(t, err)
}

func TestGitHub_Start_AlreadyAuthenticated_RedirectsToPostAuth(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sess, err := auth.CreateSession(context.Background(), s, user.ID)
	require.NoError(t, err)

	t.Cleanup(func() { _ = s.DeleteSession(context.Background(), common.HashSecret(sess.ID)) })

	u, _ := url.Parse(ts.URL + "/")
	client.Jar.SetCookies(u, []*http.Cookie{{Name: auth.SessionCookieName, Value: sess.ID, Path: "/"}})

	resp, err := client.Get(ts.URL + "/login/github")
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"),
		"already-authenticated /login/github must skip OAuth and 303 to post-auth path")
	assert.Nil(t, testutil.FindCookie(resp, githubauth.StateCookieName),
		"no state cookie should be set for an already-authenticated caller")
}

func TestGitHub_Callback_TokenExchangeFails_Returns502(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.tokenStatus = http.StatusInternalServerError
	stub.tokenBody = `{"error":"server_error"}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "The sign-in service did not complete the sign-in.",
		"token-exchange failure envelope must match the documented string")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session cookie on token-exchange failure")
}

func TestGitHub_Callback_ProfileFetchFails_Returns502(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.profileStatus = http.StatusInternalServerError

	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusBadGateway, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "Telescope could not read your profile from the sign-in service.",
		"profile-fetch failure envelope must match the documented string")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session cookie on profile-fetch failure")
}

func TestGitHub_Callback_ProviderError_AccessDenied(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf(
		"%s/login/github/callback?error=access_denied&error_description=user+denied&state=%s",
		ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"access_denied must map to 403, not the generic 400 invalid-callback path")
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "The sign-in service did not let you in.")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session cookie when the user denied access at GitHub")
}

func TestGitHub_Whoami_PopulatesGitHubFields(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 4242, "login": "eli", "name": "Eli", "avatar_url": "https://avatars.example.com/eli.png"}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	created, err := s.GetUserByProvider(context.Background(), "github", "4242")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })

	wResp, err := client.Get(ts.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	defer wResp.Body.Close()
	require.Equal(t, http.StatusOK, wResp.StatusCode)

	var payload struct {
		Status string `json:"status"`
		Data   struct {
			Type      string `json:"type"`
			Username  string `json:"username"`
			AvatarURL string `json:"avatar_url"`
		} `json:"data"`
	}
	require.NoError(t, json.NewDecoder(wResp.Body).Decode(&payload))
	assert.Equal(t, "github", payload.Data.Type,
		"AC #7: whoami data.type must be 'github' for GitHub-provider users")
	assert.Equal(t, "eli", payload.Data.Username)
	assert.Equal(t, "https://avatars.example.com/eli.png", payload.Data.AvatarURL,
		"AC #7: avatar_url must round-trip through the session-middleware path")
}

func TestGitHub_Callback_MissingCode_Returns400(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
}

func TestGitHub_Callback_StateMismatch_Returns403(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	stateCookieValue(t, ts, client, "cookie-value")
	resp, err := client.Get(ts.URL + "/login/github/callback?code=c&state=different-value")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session must be issued on state mismatch")
}

func TestGitHub_Callback_NoStateCookie_Returns403(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login/github/callback?code=c&state=s")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
}

func TestGitHub_Callback_OrgAllowed(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 100, "login": "carol", "name": "Carol", "avatar_url": "https://a/c.png"}`
	stub.orgState["acme"] = "active"

	engine := buildGitHubRouter(t, s, stub, []string{"acme"})
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	created, err := s.GetUserByProvider(context.Background(), "github", "100")
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })
}

func TestGitHub_Callback_UsernameCollision_DisambiguatesWithSuffix(t *testing.T) {
	s := requireStore(t)

	bare := testutil.UniqueUsername(t)
	testutil.CreateLocalUser(t, s, bare, "p@ssword12")

	stub := newStubGitHub(t)
	stub.profileJSON = fmt.Sprintf(`{"id": 555, "login": %q, "name": "GH User", "avatar_url": ""}`, bare)

	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode,
		"colliding GitHub login must succeed via disambiguation, not 500")

	gh, err := s.GetUserByProvider(context.Background(), "github", "555")
	require.NoError(t, err)
	assert.Equal(t, bare+"-github", gh.Username,
		"GitHub user disambiguated with the -github suffix")
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), gh.ID) })
}

func TestGitHub_Callback_InactiveUser_Forbidden(t *testing.T) {
	s := requireStore(t)
	providerUserID := "666"
	created, err := s.CreateUser(context.Background(), store.CreateUserParams{
		Username:       "deactivated-" + testutil.UniqueProviderID(t),
		FirstName:      "Deactivated",
		Provider:       "github",
		ProviderUserID: &providerUserID,
		IsActive:       false,
		AvatarURL:      "",
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), created.ID) })

	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 666, "login": "deactivated", "name": "Deactivated", "avatar_url": ""}`
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"inactive user must not be issued a session via GitHub login")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session cookie on inactive-user rejection")
}

func TestGitHub_Callback_OrgDenied(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	stub.profileJSON = `{"id": 200, "login": "dave", "name": "Dave", "avatar_url": ""}`
	stub.orgStatus["acme"] = http.StatusNotFound

	engine := buildGitHubRouter(t, s, stub, []string{"acme"})
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "s")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=c&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session on org-denied")

	_, err = s.GetUserByProvider(context.Background(), "github", "200")
	assert.True(t, errors.Is(err, store.ErrNotFound),
		"failed OAuth must NOT persist a user row")
}

func TestGitHub_LoginPageRendersButton(t *testing.T) {
	s := requireStore(t)

	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	stub := newStubGitHub(t)
	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	require.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Contains(t, string(body), `action="/login/github"`,
		"GitHub form must point at /login/github when enabled")
	assert.Contains(t, string(body), "Sign in with GitHub")
}

func TestGitHub_ForceAuthProvider_AutoSubmitScript(t *testing.T) {
	s := requireStore(t)
	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	stub := newStubGitHub(t)
	gin.SetMode(gin.TestMode)

	authHandler, err := auth.NewHandler(s, testutil.AuditRecorder(), testutil.SilentLogger(), auth.CookieConfig{Secure: false})
	require.NoError(t, err)
	authHandler.SetProviderUX(true, nil, "github")

	gh := githubauth.NewHandler(githubauth.Config{
		Audit:    testutil.AuditRecorder(),
		ClientID: "x", ClientSecret: "y", RedirectURL: "r",
		Endpoint:   oauth2.Endpoint{AuthURL: stub.server.URL + "/login/oauth/authorize", TokenURL: stub.server.URL + "/login/oauth/access_token"},
		APIBaseURL: stub.server.URL,
	}, s, testutil.SilentLogger(), auth.CookieConfig{Secure: false})

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	usersH := usershandler.NewHandler(usersSvc, s)
	rbacH := rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil)
	configH := testutil.NewConfigHandler(t)
	apiTokensH := testutil.NewAPITokensHandler(t, s)
	connsH := testutil.NewConnectionsHandler(t, s)
	srcH := testutil.NewSourcesHandler(t, s)
	svH := testutil.NewSavedViewsHandler(t, s)
	srvH := testutil.NewServicesHandler(t, s)
	engine := web.NewRouter(testutil.SilentLogger(), "", nil, s, authHandler, gh, nil, testutil.NewUIHandler(t), usersH, rbacH, configH, apiTokensH, connsH, srcH, svH, srvH, nil, nil)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	assert.Contains(t, string(body), `getElementById("github_submit").click()`,
		"force_auth_provider=\"github\" must emit the auto-submit script")
}

var _ = cookiejar.New

func TestGitHub_Callback_DefaultGroup_CreatesGroupAndAddsUser(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	providerUserID := uniqueGitHubUserID()
	username := testutil.UniqueUsername(t)
	groupName := testutil.UniqueGroupName(t)
	stub.profileJSON = fmt.Sprintf(`{"id": %s, "login": %q, "name": "Alice Doe"}`, providerUserID, username)

	engine := buildGitHubRouterWith(t, s, stub, githubRouterOpts{defaultGroup: groupName})
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "test-state-value")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=test-code&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	ctx := context.Background()
	created, err := s.GetUserByProvider(ctx, "github", providerUserID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, created.ID) })

	group, err := s.GetGroupBySlug(ctx, groupName)
	require.NoError(t, err, "default_group must be created on first login")
	t.Cleanup(func() { _ = s.DeleteGroup(ctx, group.ID) })

	groupIDs, err := s.ListUserGroupIDs(ctx, created.ID)
	require.NoError(t, err)
	assert.Contains(t, groupIDs, group.ID)
}

func TestGitHub_Callback_DefaultGroup_ReusesGroupAndIsIdempotent(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	groupName := testutil.UniqueGroupName(t)
	group, err := s.CreateGroup(ctx, groupName, groupName)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteGroup(ctx, group.ID) })

	stub := newStubGitHub(t)
	providerUserID := uniqueGitHubUserID()
	username := testutil.UniqueUsername(t)
	stub.profileJSON = fmt.Sprintf(`{"id": %s, "login": %q, "name": "Alice Doe"}`, providerUserID, username)

	engine := buildGitHubRouterWith(t, s, stub, githubRouterOpts{defaultGroup: groupName})
	ts, client := testutil.NewServer(t, engine)

	for i := 0; i < 2; i++ {
		state := stateCookieValue(t, ts, client, fmt.Sprintf("test-state-%d", i))
		resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=test-code&state=%s", ts.URL, state))
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	}

	created, err := s.GetUserByProvider(ctx, "github", providerUserID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, created.ID) })

	groupIDs, err := s.ListUserGroupIDs(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, []int64{group.ID}, groupIDs, "repeat logins must not duplicate membership")
}

func TestGitHub_Callback_NoDefaultGroup_LeavesUserUngrouped(t *testing.T) {
	s := requireStore(t)
	stub := newStubGitHub(t)
	providerUserID := uniqueGitHubUserID()
	username := testutil.UniqueUsername(t)
	stub.profileJSON = fmt.Sprintf(`{"id": %s, "login": %q, "name": "Alice Doe"}`, providerUserID, username)

	engine := buildGitHubRouter(t, s, stub, nil)
	ts, client := testutil.NewServer(t, engine)

	state := stateCookieValue(t, ts, client, "test-state-value")
	resp, err := client.Get(fmt.Sprintf("%s/login/github/callback?code=test-code&state=%s", ts.URL, state))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	ctx := context.Background()
	created, err := s.GetUserByProvider(ctx, "github", providerUserID)
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, created.ID) })

	groupIDs, err := s.ListUserGroupIDs(ctx, created.ID)
	require.NoError(t, err)
	assert.Empty(t, groupIDs)
}

var githubUserIDSeq atomic.Int64

func uniqueGitHubUserID() string {
	return strconv.FormatInt(time.Now().UnixNano()+githubUserIDSeq.Add(1), 10)
}
