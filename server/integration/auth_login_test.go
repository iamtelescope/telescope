package integration

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestAuth_LoginHappyPath(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	form := url.Values{"username": {user.Username}, "password": {"p@ssword12"}}
	resp, err := testutil.PostForm(t, ts, client, "/login", form)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))

	cookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, cookie)

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(cookie.Value))
	require.NoError(t, err, "session row should exist after login")

	got, err := s.GetUserByID(context.Background(), user.ID)
	require.NoError(t, err)
	require.NotNil(t, got.LastLoginAt)
	assert.WithinDuration(t, time.Now().UTC(), *got.LastLoginAt, 5*time.Second)
}

func TestAuth_LoginSadPaths(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	cases := []struct {
		name string
		form url.Values
	}{
		{"wrong password", url.Values{"username": {user.Username}, "password": {"wrong-pwd"}}},
		{"unknown email", url.Values{"username": {testutil.UniqueUsername(t)}, "password": {"p@ssword12"}}},
		{"empty email", url.Values{"username": {""}, "password": {"p@ssword12"}}},
		{"empty password", url.Values{"username": {user.Username}, "password": {""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := testutil.PostForm(t, ts, client, "/login", tc.form)
			require.NoError(t, err)
			resp.Body.Close()
			assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
			assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
				"no session cookie on failed login")
		})
	}
}

func TestAuth_LoginInactiveUser_401(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, s.SetUserActive(context.Background(), user.ID, false))

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := testutil.PostForm(t, ts, client, "/login",
		url.Values{"username": {user.Username}, "password": {"p@ssword12"}})
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestAuth_LoginRotatesSessionKey(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, _ := testutil.NewServer(t, engine)

	form := url.Values{"username": {user.Username}, "password": {"p@ssword12"}}

	keys := make(map[string]struct{})
	for i := 0; i < 5; i++ {
		jar, _ := cookiejar.New(nil)
		cli := &http.Client{
			Jar:           jar,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		resp, err := testutil.PostForm(t, ts, cli, "/login", form)
		require.NoError(t, err)
		resp.Body.Close()
		require.Equal(t, http.StatusSeeOther, resp.StatusCode)

		cookie := testutil.FindCookie(resp, auth.SessionCookieName)
		require.NotNil(t, cookie)

		key := cookie.Value
		t.Cleanup(func() {
			_ = s.DeleteSession(context.Background(), common.HashSecret(key))
		})
		_, dup := keys[key]
		assert.False(t, dup, "fixation defense: each login produces a fresh key")
		keys[key] = struct{}{}
	}
}

func TestAuth_LogoutClearsCookieAndDeletesSession(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	form := url.Values{"username": {user.Username}, "password": {"p@ssword12"}}
	resp, err := testutil.PostForm(t, ts, client, "/login", form)
	require.NoError(t, err)
	resp.Body.Close()

	loginCookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, loginCookie)

	out, err := testutil.PostForm(t, ts, client, "/logout", url.Values{})
	require.NoError(t, err)
	defer out.Body.Close()
	assert.Equal(t, http.StatusSeeOther, out.StatusCode)
	assert.Equal(t, "/login", out.Header.Get("Location"))

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(loginCookie.Value))
	assert.Error(t, err, "session row should have been deleted")

	uri, _ := url.Parse(ts.URL)
	client.Jar.SetCookies(uri, []*http.Cookie{loginCookie})

	out2, err := testutil.PostForm(t, ts, client, "/logout", url.Values{})
	require.NoError(t, err)
	out2.Body.Close()
	assert.Equal(t, http.StatusSeeOther, out2.StatusCode)
}
