package auth

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

// Only the four login-attempt calls are real. The counter is what these tests
// are about, and a fake keeps the interleaving in the test's hands instead of
// leaving it to whoever wins a race against a database.
type fakeAttemptStore struct {
	store.Store

	mu   sync.Mutex
	rows map[string]*fakeAttemptRow
}

type fakeAttemptRow struct {
	windowStart time.Time
	count       int
}

func newFakeAttemptStore() *fakeAttemptStore {
	return &fakeAttemptStore{rows: map[string]*fakeAttemptRow{}}
}

func (f *fakeAttemptStore) CountLoginAttempts(_ context.Context, key string, windowStart time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[key]
	if !ok || row.windowStart.Before(windowStart) {
		return 0, nil
	}
	return row.count, nil
}

func (f *fakeAttemptStore) IncrLoginAttempts(_ context.Context, key string, windowStart, _ time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[key]
	switch {
	case !ok:
		f.rows[key] = &fakeAttemptRow{windowStart: windowStart, count: 1}
	case row.windowStart.Before(windowStart):
		row.windowStart = windowStart
		row.count = 1
	default:
		row.count++
	}
	return f.rows[key].count, nil
}

// Mirrors the store: a refund only touches the window it names.
func (f *fakeAttemptStore) DecrLoginAttempts(_ context.Context, key string, windowStart time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	row, ok := f.rows[key]
	if !ok || !row.windowStart.Equal(windowStart) || row.count == 0 {
		return nil
	}
	row.count--
	return nil
}

func (f *fakeAttemptStore) ResetLoginAttempts(_ context.Context, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, key)
	return nil
}

func (f *fakeAttemptStore) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row, ok := f.rows[key]; ok {
		return row.count
	}
	return 0
}

const attemptTestAddr = "203.0.113.9"

func attemptHandler(st store.Store) *Handler {
	return &Handler{store: st, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		audit: audit.NewRecorder(audit.Privacy{ClientIP: config.ClientIPFull}, false, nil), limiterKey: []byte("k")}
}

func attemptContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	req := httptest.NewRequest("POST", "/login", nil)
	req.RemoteAddr = attemptTestAddr + ":1234"
	c.Request = req
	return c
}

// The sequence postLogin runs on a successful sign-in -- admit, clear the
// counter, unwind -- with somebody else's wrong password admitted in between.
// The refund used to name the key alone, so it came out of that newer
// reservation and the failure went uncounted.
func TestAdmitAttempt_ClearedCounterIsNotRefundedAgain(t *testing.T) {
	st := newFakeAttemptStore()
	h := attemptHandler(st)
	const username = "victim"
	userKey := userAttemptKey(username)
	userAddrKey := h.userAddrAttemptKey(username, attemptTestAddr)
	addrKey := h.addrAttemptKey(attemptTestAddr)

	c := attemptContext(t)
	release, ok := h.admitAttempt(c, username)
	require.True(t, ok)
	require.Equal(t, 1, st.count(userKey), "the attempt takes its slot on admission")
	require.Equal(t, 1, st.count(userAddrKey))
	require.Equal(t, 1, st.count(addrKey))

	h.clearUserAttempts(c, username)
	require.Zero(t, st.count(userKey))
	require.Zero(t, st.count(userAddrKey))

	otherC := attemptContext(t)
	_, ok = h.admitAttempt(otherC, username)
	require.True(t, ok)
	chargeAttempt(otherC)
	require.Equal(t, 1, st.count(userKey))
	require.Equal(t, 1, st.count(userAddrKey))

	release()

	assert.Equal(t, 1, st.count(userKey),
		"the failure admitted after the reset must still be counted")
	assert.Equal(t, 1, st.count(userAddrKey),
		"in both of the counters the success cleared")
	assert.Equal(t, 1, st.count(addrKey),
		"the address slot is still handed back: a successful sign-in must not spend the shared allowance")
}

// Nothing was cleared and no credential was spent, so both slots go back --
// this is what keeps malformed input and an outage out of the counters.
func TestAdmitAttempt_UnchargedAttemptGivesBothSlotsBack(t *testing.T) {
	st := newFakeAttemptStore()
	h := attemptHandler(st)
	const username = "victim"

	release, ok := h.admitAttempt(attemptContext(t), username)
	require.True(t, ok)
	release()

	assert.Zero(t, st.count(userAttemptKey(username)))
	assert.Zero(t, st.count(h.userAddrAttemptKey(username, attemptTestAddr)))
	assert.Zero(t, st.count(h.addrAttemptKey(attemptTestAddr)))
}

// A rejected credential keeps its slot, which is the whole point of charging it.
func TestAdmitAttempt_ChargedAttemptKeepsItsSlot(t *testing.T) {
	st := newFakeAttemptStore()
	h := attemptHandler(st)
	const username = "victim"

	c := attemptContext(t)
	release, ok := h.admitAttempt(c, username)
	require.True(t, ok)
	chargeAttempt(c)
	release()

	assert.Equal(t, 1, st.count(userAttemptKey(username)))
	assert.Equal(t, 1, st.count(h.userAddrAttemptKey(username, attemptTestAddr)))
	assert.Equal(t, 1, st.count(h.addrAttemptKey(attemptTestAddr)))
}

func fillAttempts(t *testing.T, st *fakeAttemptStore, key string, rule limitRule) {
	t.Helper()
	window := time.Now().UTC().Truncate(rule.window)
	for i := 0; i < rule.max; i++ {
		_, err := st.IncrLoginAttempts(context.Background(), key, window, window)
		require.NoError(t, err)
	}
}

func TestAdmitAttempt_FailuresFromOneAddressLockOnlyThatAddress(t *testing.T) {
	st := newFakeAttemptStore()
	h := attemptHandler(st)
	const username = "victim"
	fillAttempts(t, st, h.userAddrAttemptKey(username, "198.51.100.7"), limitByUserAddr)

	_, ok := h.admitAttempt(attemptContext(t), username)
	assert.True(t, ok, "another address must still be admitted for the same username")
}

func TestAdmitAttempt_DeniedUsernameReleasesTheEarlierSlots(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  func(h *Handler, username string) string
		rule limitRule
	}{
		{"user_addr", func(h *Handler, u string) string { return h.userAddrAttemptKey(u, attemptTestAddr) }, limitByUserAddr},
		{"user", func(h *Handler, u string) string { return userAttemptKey(u) }, limitByUser},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newFakeAttemptStore()
			h := attemptHandler(st)
			const username = "victim"
			full := tc.key(h, username)
			fillAttempts(t, st, full, tc.rule)

			_, ok := h.admitAttempt(attemptContext(t), username)
			require.False(t, ok, "a username at its ceiling must be refused")
			assert.Equal(t, tc.rule.max, st.count(full), "the refusal must not add to the full counter")
			for _, k := range []string{
				h.addrAttemptKey(attemptTestAddr),
				h.userAddrAttemptKey(username, attemptTestAddr),
				userAttemptKey(username),
			} {
				if k != full {
					assert.Zero(t, st.count(k), "slot %s taken on the way in has to be given back", k)
				}
			}
		})
	}
}

func TestDenyAttempt_SaysWhichLimitWasReached(t *testing.T) {
	h := attemptHandler(newFakeAttemptStore())
	for _, tc := range []struct {
		rule limitRule
		text string
	}{
		{limitByAddr, "from this address"},
		{limitByUserAddr, "from this address"},
		{limitByUser, "for this account"},
	} {
		gin.SetMode(gin.TestMode)
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/login", nil)
		c.Request.Header.Set("Accept", "text/html")

		h.denyAttempt(c, "victim", attemptTestAddr, tc.rule, reasonRateLimited)

		assert.Equal(t, 429, w.Code, tc.rule.name)
		assert.Contains(t, w.Body.String(), tc.text, tc.rule.name)
	}
}
