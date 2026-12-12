package integration

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestCSRF_GetIssuesCookieAndForm(t *testing.T) {
	s := requireStore(t)
	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/login")
	require.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	cookie := testutil.FindCookie(resp, auth.CSRFCookieName)
	require.NotNil(t, cookie, "CSRF cookie must be set on GET /login")
	assert.False(t, cookie.HttpOnly,
		"CSRF cookie is JS-readable so the SPA's http.js can copy it into X-CSRFToken; XSS exfiltration is mitigated by the session cookie being HttpOnly")
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)

	needle := `name="_csrf" value="` + cookie.Value + `"`
	assert.Contains(t, string(body), needle,
		"login form must embed the same CSRF token as the cookie")
}

func TestCSRF_LogoutCrossSiteBlocked(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	sessionCookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, sessionCookie)

	attackerCli := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/logout", strings.NewReader(""))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(sessionCookie)
	atkResp, err := attackerCli.Do(req)
	require.NoError(t, err)
	atkResp.Body.Close()

	assert.Equal(t, http.StatusForbidden, atkResp.StatusCode,
		"cross-site POST /logout must be rejected")

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(sessionCookie.Value))
	assert.NoError(t, err, "session row must be preserved after blocked CSRF")
}

func TestCSRF_PostWithMatchingTokenSucceeds(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
}

func TestCSRF_SkipPathsNoCookie(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, _ := testutil.NewServer(t, engine)

	for _, path := range []string{"/healthz", "/readyz"} {
		t.Run(path, func(t *testing.T) {
			cli := &http.Client{}
			resp, err := cli.Get(ts.URL + path)
			require.NoError(t, err)
			resp.Body.Close()
			assert.Nil(t, testutil.FindCookie(resp, auth.CSRFCookieName),
				"%s must not issue a CSRF cookie", path)
		})
	}
}

func TestCSRF_APIPathReturnsJSON(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, _ := testutil.NewServer(t, engine)

	cli := &http.Client{}
	resp, err := cli.Post(ts.URL+"/api/anything", "application/json", strings.NewReader("{}"))
	require.NoError(t, err)
	resp.Body.Close()

	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Contains(t, resp.Header.Get("Content-Type"), "application/json")
}

var _ = cookiejar.New

func TestCSRF_APageOnAnotherPortCannotChangeThings(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)
	token := testutil.EnsureCSRFToken(t, ts, client)

	own, err := url.Parse(ts.URL)
	require.NoError(t, err)
	otherPort := own.Scheme + "://" + own.Hostname() + ":1"

	post := func(origin string, header bool, body, contentType string) int {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/ui/v1/connections", strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", contentType)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if header {
			req.Header.Set(auth.CSRFHeaderName, token)
		}
		resp, err := client.Do(req)
		require.NoError(t, err)
		resp.Body.Close()
		return resp.StatusCode
	}
	form := "application/x-www-form-urlencoded"
	field := auth.CSRFFormField + "=" + token

	assert.Equal(t, http.StatusForbidden, post(otherPort, false, field, form),
		"a form on another port of the host, with the token it read from the cookie")
	assert.Equal(t, http.StatusForbidden, post(otherPort, true, "{}", "application/json"),
		"another port of the host is another origin, with the header too")
	assert.Equal(t, http.StatusForbidden, post(ts.URL, false, field, form),
		"the session API does not take the token from a form field")
	assert.Equal(t, http.StatusForbidden, post("", false, field, form))
	assert.NotEqual(t, http.StatusForbidden, post(ts.URL, true, "{}", "application/json"),
		"the own origin with the header passes the check")
}
