package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

func buildHardenedLoginRouter(t *testing.T, s store.Store, allowed []string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	authHandler := testutil.NewAuthHandler(t, s)
	authHandler.SetProviderUX(true, nil, "github")
	authHandler.SetAllowedLocalUsers(allowed)

	usersSvc := usersdomain.NewService(s, testutil.AuditRecorder())
	return web.NewRouter(testutil.SilentLogger(), "", nil, s, authHandler, nil, nil,
		testutil.NewUIHandler(t),
		usershandler.NewHandler(usersSvc, s),
		rbachandler.NewHandler(rbacdomain.NewService(s, testutil.AuditRecorder()), nil),
		testutil.NewConfigHandler(t),
		testutil.NewAPITokensHandler(t, s),
		testutil.NewConnectionsHandler(t, s),
		testutil.NewSourcesHandler(t, s),
		testutil.NewSavedViewsHandler(t, s),
		testutil.NewServicesHandler(t, s),
		nil, nil)
}

func postLoginForm(t *testing.T, srv *httptest.Server, username, password string) *http.Response {
	t.Helper()
	client := newCookieClient(t)
	csrf := testutil.EnsureCSRFToken(t, srv, client)
	form := url.Values{
		"username":         {username},
		"password":         {password},
		auth.CSRFFormField: {csrf},
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/login",
		strings.NewReader(form.Encode()))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := client.Do(req)
	require.NoError(t, err)
	return resp
}

var localAddrKey = auth.AddrAttemptKey(testutil.LimiterKey, "127.0.0.1")

func localUserAddrKey(username string) string {
	return auth.UserAddrAttemptKey(testutil.LimiterKey, username, "127.0.0.1")
}

func loginKeys(username string) []string {
	return []string{localAddrKey, localUserAddrKey(username), "user:" + username}
}

func fillAttempts(t *testing.T, s store.Store, key string, n int) {
	t.Helper()
	window := currentAttemptWindow()
	for i := 0; i < n; i++ {
		_, err := s.IncrLoginAttempts(t.Context(), key, window, window.Add(-24*time.Hour))
		require.NoError(t, err)
	}
}

func clearAttempts(t *testing.T, s store.Store, keys ...string) {
	t.Helper()
	for _, k := range keys {
		require.NoError(t, s.ResetLoginAttempts(t.Context(), k))
	}
}

func TestAuth_AllowedLocalUsers_BlocksUnlistedUserWithValidPassword(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, []string{"someone-else"})
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, loginKeys(user.Username)...)

	resp := postLoginForm(t, srv, user.Username, "p@ssword12")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode,
		"a correct password must not log in a user missing from allowed_local_users")
	assert.Nil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"no session cookie may be issued for a disallowed local user")
}

func TestAuth_AllowedLocalUsers_PermitsListedUser(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, []string{user.Username})
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, loginKeys(user.Username)...)

	resp := postLoginForm(t, srv, user.Username, "p@ssword12")
	defer resp.Body.Close()

	assert.Equal(t, http.StatusSeeOther, resp.StatusCode)
	assert.NotNil(t, testutil.FindCookie(resp, auth.SessionCookieName),
		"a listed local user must still be able to log in")
}

// The counters live in fixed 15-minute windows, and a boundary crossed
// mid-test resets them underneath it: the arithmetic these tests pin only
// holds inside one window. Under -race an argon2 hash takes long enough that a
// run of them can straddle a boundary, which arrives as a random CI failure
// rather than as anything about the limiter. Assert after the run, and repeat
// the rare run that straddled.
func withinOneAttemptWindow[T any](t *testing.T, run func() T) T {
	t.Helper()
	for try := 0; try < 3; try++ {
		before := currentAttemptWindow()
		got := run()
		if currentAttemptWindow().Equal(before) {
			return got
		}
		t.Log("the attempt window rolled over mid-test; running again inside the new one")
	}
	t.Fatal("the attempt window kept rolling over mid-test")
	var zero T
	return zero
}

func currentAttemptWindow() time.Time {
	return time.Now().UTC().Truncate(15 * time.Minute)
}

// Match limitByUserAddr.max and limitByUser.max in internal/auth, which are
// unexported.
const (
	loginFailureAllowance = 10
	loginAccountCeiling   = 100
)

type loginAttemptResult struct {
	code       int
	retryAfter string
}

func TestAuth_LoginRateLimit_BlocksAfterRepeatedFailures(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)
	defer clearAttempts(t, s, loginKeys(user.Username)...)

	results := withinOneAttemptWindow(t, func() []loginAttemptResult {
		clearAttempts(t, s, loginKeys(user.Username)...)
		out := make([]loginAttemptResult, 0, 15)
		for attempt := 1; attempt <= 15; attempt++ {
			resp := postLoginForm(t, srv, user.Username, "wrong-password")
			out = append(out, loginAttemptResult{
				code:       resp.StatusCode,
				retryAfter: resp.Header.Get("Retry-After"),
			})
			resp.Body.Close()
			if resp.StatusCode == http.StatusTooManyRequests {
				break
			}
		}
		return out
	})

	blockedAt := 0
	for i, r := range results {
		if r.code == http.StatusTooManyRequests {
			blockedAt = i + 1
			assert.NotEmpty(t, r.retryAfter,
				"a throttled response must tell the caller when to retry")
			break
		}
		require.Equal(t, http.StatusUnauthorized, r.code,
			fmt.Sprintf("attempt %d should be a plain rejection", i+1))
	}
	require.NotZero(t, blockedAt, "repeated failures must eventually be rate limited")

	// Exact, not "eventually": the e2e task asserts this same number against
	// the shipped binary, so the arithmetic is pinned in both places.
	assert.Equal(t, 11, blockedAt,
		"the first refusal must come one attempt after the allowance is spent")
}

func TestAuth_LoginRateLimit_ThrottledAccountIsRefusedEvenWithRightPassword(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)
	defer clearAttempts(t, s, loginKeys(user.Username)...)

	code := withinOneAttemptWindow(t, func() int {
		clearAttempts(t, s, loginKeys(user.Username)...)

		// The allowance is spent directly rather than through eleven sign-in
		// attempts: what this pins is that the ceiling is consulted before the
		// password, and driving that many argon2 hashes through HTTP only made
		// the test slow enough to straddle a window boundary.
		fillAttempts(t, s, localUserAddrKey(user.Username), loginFailureAllowance)

		resp := postLoginForm(t, srv, user.Username, "p@ssword12")
		defer resp.Body.Close()
		return resp.StatusCode
	})

	assert.Equal(t, http.StatusTooManyRequests, code,
		"the limit must apply before the credential check, so even a correct password is refused")
}

func TestAuth_LoginRateLimit_SuccessClearsUserCounter(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, loginKeys(user.Username)...)

	for i := 0; i < 5; i++ {
		resp := postLoginForm(t, srv, user.Username, "wrong-password")
		resp.Body.Close()
	}

	resp := postLoginForm(t, srv, user.Username, "p@ssword12")
	resp.Body.Close()
	require.Equal(t, http.StatusSeeOther, resp.StatusCode)

	for _, key := range []string{localUserAddrKey(user.Username), "user:" + user.Username} {
		n, err := s.CountLoginAttempts(t.Context(), key, time.Unix(0, 0).UTC())
		require.NoError(t, err)
		assert.Zero(t, n, "a successful login must clear %s", key)
	}

	clearAttempts(t, s, loginKeys(user.Username)...)
}

// Reading the counter on the way in and writing it on the way out let a burst
// of requests all pass the same check: every one of them saw the value from
// before any of the others had been counted, so the allowance bounded only
// what arrived after the first of them finished.
func TestAuth_LoginRateLimit_ConcurrentBurstCannotOutrunTheLimit(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, loginKeys(user.Username)...)
	defer clearAttempts(t, s, loginKeys(user.Username)...)

	const burst = 40
	var admitted, throttled atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < burst; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp := postLoginForm(t, srv, user.Username, "wrong-password")
			defer resp.Body.Close()
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				admitted.Add(1)
			case http.StatusTooManyRequests:
				throttled.Add(1)
			}
		}()
	}
	wg.Wait()

	assert.LessOrEqual(t, admitted.Load(), int64(10),
		"no more password checks than the allowance may run, however many arrive at once")
	assert.Equal(t, int64(burst), admitted.Load()+throttled.Load(),
		"every request must be either checked or throttled")
}

// The failure used to be recorded with the request's own context, so a caller
// who disconnected while their password was being hashed was never counted.
// Taking the attempt on admission means there is nothing left to lose: a
// counter that cannot be written refuses the attempt instead.
func TestAuth_LoginRateLimit_AttemptIsCountedBeforeTheCredentialCheck(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, loginKeys(user.Username)...)
	defer clearAttempts(t, s, loginKeys(user.Username)...)

	resp := postLoginForm(t, srv, user.Username, "wrong-password")
	resp.Body.Close()

	for _, key := range []string{localUserAddrKey(user.Username), "user:" + user.Username} {
		n, err := s.CountLoginAttempts(t.Context(), key, time.Unix(0, 0).UTC())
		require.NoError(t, err)
		assert.Equal(t, 1, n, "a rejected credential must leave its attempt counted in %s", key)
	}
}

// Malformed input and an outage spend no password work, so they must not
// spend the allowance either -- the attempt taken on admission is handed back.
func TestAuth_LoginRateLimit_NonCredentialFailuresDoNotSpendTheAllowance(t *testing.T) {
	s := requireStore(t)

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)

	clearAttempts(t, s, localAddrKey)
	defer clearAttempts(t, s, localAddrKey)

	before, err := s.CountLoginAttempts(t.Context(), localAddrKey, time.Unix(0, 0).UTC())
	require.NoError(t, err)

	resp := postLoginForm(t, srv, "", "")
	resp.Body.Close()

	// The response is written before the handler returns, so the slot comes
	// back a moment after the client has already read it.
	require.Eventually(t, func() bool {
		after, err := s.CountLoginAttempts(t.Context(), localAddrKey, time.Unix(0, 0).UTC())
		require.NoError(t, err)
		return after == before
	}, 2*time.Second, 10*time.Millisecond,
		"a submission that never reached a credential check must cost nothing")
}

// A refund used to name only the key, and the counter is a sum: a request still
// in flight when the window rolled over subtracted from the new window's count,
// which belongs to whoever arrived after the roll.
func TestAuth_LoginRateLimit_RefundCannotReachAnotherWindow(t *testing.T) {
	s := requireStore(t)
	key := "user:" + testutil.UniqueUsername(t)
	ctx := t.Context()
	defer clearAttempts(t, s, key)

	oldWindow := time.Now().UTC().Truncate(15 * time.Minute).Add(-15 * time.Minute)
	newWindow := oldWindow.Add(15 * time.Minute)
	prune := time.Now().UTC().Add(-24 * time.Hour)

	n, err := s.IncrLoginAttempts(ctx, key, oldWindow, prune)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the slot is taken in the window that is current at the time")

	n, err = s.IncrLoginAttempts(ctx, key, newWindow, prune)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the roll resets the counter for the new window")

	require.NoError(t, s.DecrLoginAttempts(ctx, key, oldWindow))

	n, err = s.CountLoginAttempts(ctx, key, newWindow)
	require.NoError(t, err)
	assert.Equal(t, 1, n,
		"a refund for the old window must not take the new window's reservation away")

	require.NoError(t, s.DecrLoginAttempts(ctx, key, newWindow))
	n, err = s.CountLoginAttempts(ctx, key, newWindow)
	require.NoError(t, err)
	assert.Zero(t, n, "a refund naming its own window still works")
}

func TestAuth_LoginRateLimit_FailuresFromAnotherAddressDoNotLockTheOwnerOut(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	otherKey := auth.UserAddrAttemptKey(testutil.LimiterKey, user.Username, "198.51.100.7")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)
	keys := append(loginKeys(user.Username), otherKey)
	defer clearAttempts(t, s, keys...)

	codes := withinOneAttemptWindow(t, func() [2]int {
		clearAttempts(t, s, keys...)
		fillAttempts(t, s, otherKey, loginFailureAllowance)
		fillAttempts(t, s, "user:"+user.Username, loginFailureAllowance)

		resp := postLoginForm(t, srv, user.Username, "p@ssword12")
		resp.Body.Close()
		fromHere := resp.StatusCode

		fillAttempts(t, s, localUserAddrKey(user.Username), loginFailureAllowance)
		resp = postLoginForm(t, srv, user.Username, "p@ssword12")
		resp.Body.Close()
		return [2]int{fromHere, resp.StatusCode}
	})

	assert.Equal(t, http.StatusSeeOther, codes[0],
		"failures from another address must not refuse the owner's right password")
	assert.Equal(t, http.StatusTooManyRequests, codes[1],
		"failures from this address still lock this address out")
}

func TestAuth_LoginRateLimit_AccountCeilingAcrossAddresses(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	engine := buildHardenedLoginRouter(t, s, nil)
	srv, _ := testutil.NewServer(t, engine)
	defer clearAttempts(t, s, loginKeys(user.Username)...)

	code := withinOneAttemptWindow(t, func() int {
		clearAttempts(t, s, loginKeys(user.Username)...)
		fillAttempts(t, s, "user:"+user.Username, loginAccountCeiling)

		resp := postLoginForm(t, srv, user.Username, "p@ssword12")
		defer resp.Body.Close()
		return resp.StatusCode
	})

	assert.Equal(t, http.StatusTooManyRequests, code,
		"failures spread over many addresses still meet the account's ceiling")
	n, err := s.CountLoginAttempts(t.Context(), localUserAddrKey(user.Username), time.Unix(0, 0).UTC())
	require.NoError(t, err)
	assert.Zero(t, n, "the refused attempt gives back the slot it took from this address")
}
