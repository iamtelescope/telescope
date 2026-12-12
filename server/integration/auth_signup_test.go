package integration

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestAuth_SignupHappyPath_FirstUserBecomesAdmin(t *testing.T) {
	s := requireStore(t)
	testutil.TruncateAll(t, s)

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	form := url.Values{}
	form.Set("name", "Alice")
	form.Set("username", "admin@example.com")
	form.Set("password", "p@ssword12")

	resp, err := testutil.PostForm(t, ts, client, "/signup", form)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode, "signup happy path returns 303")
	assert.Equal(t, auth.DefaultPostAuthPath, resp.Header.Get("Location"))

	cookie := testutil.FindCookie(resp, auth.SessionCookieName)
	require.NotNil(t, cookie, "session cookie must be set")
	assert.True(t, cookie.HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)

	got, err := s.GetUserByUsername(context.Background(), "admin@example.com")
	require.NoError(t, err)
	t.Cleanup(func() { testutil.TruncateAll(t, s) })
	assert.NotNil(t, got.PasswordHash)

	withGroups, err := s.GetUserWithGroupsByID(context.Background(), got.ID)
	require.NoError(t, err)
	require.Len(t, withGroups.Groups, 1)
	assert.Equal(t, rbac.AdminGroupSlug, withGroups.Groups[0].Name, "first user must join the admins group")

	perms, err := rbac.GlobalPermissionsFor(context.Background(), s, model.Principal{ID: got.ID, Username: got.Username})
	require.NoError(t, err)
	assert.Contains(t, perms, rbac.PermGrantGlobalRole, "first user must be an admin through RBAC")

	_, _, err = s.GetSessionWithUser(context.Background(), common.HashSecret(cookie.Value))
	require.NoError(t, err)
}

func TestAuth_SignupSecondAttempt_403(t *testing.T) {
	s := requireStore(t)
	testutil.TruncateAll(t, s)
	testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	resp, err := client.Get(ts.URL + "/signup")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)

	form := url.Values{"username": {"x@x.com"}, "password": {"p@ssword12"}}
	resp2, err := testutil.PostForm(t, ts, client, "/signup", form)
	require.NoError(t, err)
	defer resp2.Body.Close()
	assert.Equal(t, http.StatusForbidden, resp2.StatusCode)
}

func TestAuth_SignupValidationFailures(t *testing.T) {
	s := requireStore(t)
	engine := testutil.NewRouter(t, s)
	ts, client := testutil.NewServer(t, engine)

	cases := []struct {
		name string
		form url.Values
	}{
		{"empty email", url.Values{"username": {""}, "password": {"p@ssword12"}}},
		{"empty password", url.Values{"username": {"a@b.com"}, "password": {""}}},
		{"too short", url.Values{"username": {"a@b.com"}, "password": {"short"}}},
		{"too long", url.Values{"username": {"a@b.com"}, "password": {strings.Repeat("a", 1500)}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testutil.TruncateAll(t, s)
			resp, err := testutil.PostForm(t, ts, client, "/signup", tc.form)
			require.NoError(t, err)
			defer resp.Body.Close()
			assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
			n, err := s.CountUsers(context.Background())
			require.NoError(t, err)
			assert.Zero(t, n, "no user should be created on validation failure")
		})
	}
}

func TestAuth_SignupRace(t *testing.T) {
	s := requireStore(t)
	testutil.TruncateAll(t, s)
	t.Cleanup(func() { testutil.TruncateAll(t, s) })

	engine := testutil.NewRouter(t, s)
	ts, _ := testutil.NewServer(t, engine)

	const n = 50
	const sharedUsername = "race@example.com"
	var wins, losses, badRequests, others int64
	var firstOtherStatus int64
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		i := i
		go func() {
			defer wg.Done()

			jar, _ := cookiejar.New(nil)
			cli := &http.Client{
				Jar: jar,
				CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				},
			}
			getResp, err := cli.Get(ts.URL + "/signup")
			if err != nil {
				t.Errorf("racer-%d: GET /signup: %v", i, err)
				return
			}
			getResp.Body.Close()
			tsURL, _ := url.Parse(ts.URL)
			var csrfToken string
			for _, c := range jar.Cookies(tsURL) {
				if c.Name == auth.CSRFCookieName {
					csrfToken = c.Value
					break
				}
			}
			if csrfToken == "" {
				t.Errorf("racer-%d: no CSRF cookie issued by GET /signup", i)
				return
			}

			<-start
			form := url.Values{
				"_csrf":    {csrfToken},
				"username": {sharedUsername},
				"password": {"p@ssword12"},
				"name":     {"racer-" + testutil.Itoa(i)},
			}
			resp, err := cli.PostForm(ts.URL+"/signup", form)
			if err != nil {
				t.Errorf("racer-%d: PostForm: %v", i, err)
				return
			}
			resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusSeeOther:
				atomic.AddInt64(&wins, 1)
			case http.StatusForbidden:
				atomic.AddInt64(&losses, 1)
			case http.StatusBadRequest:

				atomic.AddInt64(&badRequests, 1)
			default:
				atomic.AddInt64(&others, 1)
				atomic.CompareAndSwapInt64(&firstOtherStatus, 0, int64(resp.StatusCode))
			}
		}()
	}
	close(start)
	wg.Wait()

	assert.EqualValues(t, 0, others, "unexpected status code from at least one racer (first: %d)", atomic.LoadInt64(&firstOtherStatus))
	assert.EqualValues(t, 0, badRequests, "any 400 response means the serialization point failed")
	assert.EqualValues(t, 1, wins, "exactly one signup must win the race")
	assert.EqualValues(t, n-1, losses, "all losers must see 403 (signup-disabled), proving the count-after-lock branch fired")

	count, err := s.CountUsers(context.Background())
	require.NoError(t, err)
	assert.EqualValues(t, 1, count, "exactly one user row in DB after the race")
}
