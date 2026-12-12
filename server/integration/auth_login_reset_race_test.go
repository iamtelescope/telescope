package integration

import (
	"context"
	"database/sql"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

type raceResult struct {
	status int
	err    error
}

type rowLock struct {
	db  *sql.DB
	tx  *sql.Tx
	pid int64
}

func lockUserRow(t *testing.T, userID int64) *rowLock {
	t.Helper()
	db, err := sql.Open("pgx", testDSN(t))
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	tx, err := db.BeginTx(context.Background(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var pid int64
	require.NoError(t, tx.QueryRow(`SELECT pg_backend_pid()`).Scan(&pid))
	_, err = tx.Exec(`SELECT id FROM users WHERE id = $1 FOR UPDATE`, userID)
	require.NoError(t, err)
	return &rowLock{db: db, tx: tx, pid: pid}
}

func (l *rowLock) waitForWaiter(t *testing.T, behind []int64) int64 {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		var pid int64
		err := l.db.QueryRow(`
			SELECT pid FROM pg_stat_activity
			WHERE wait_event_type = 'Lock'
			  AND pg_blocking_pids(pid) && $1::int[]
			  AND NOT (pid = ANY($1::int[]))
			LIMIT 1`, behind).Scan(&pid)
		if err == nil {
			return pid
		}
		require.ErrorIs(t, err, sql.ErrNoRows)
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("no backend queued behind %v", behind)
	return 0
}

func (l *rowLock) release(t *testing.T) {
	t.Helper()
	require.NoError(t, l.tx.Rollback())
}

func TestLogin_OldPasswordLosesRaceWithInviteReset(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "oldpassword1")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	attacker := newCookieClient(t)
	testutil.EnsureCSRFToken(t, srv, attacker)

	lock := lockUserRow(t, target.ID)

	reset := make(chan raceResult, 1)
	go func() {
		resp, err := postJSON(t, srv, adminClient,
			"/ui/v1/rbac/users/"+url.PathEscape(targetUsername)+"/regenerate-invite", nil)
		if err != nil {
			reset <- raceResult{err: err}
			return
		}
		resp.Body.Close()
		reset <- raceResult{status: resp.StatusCode}
	}()
	resetPID := lock.waitForWaiter(t, []int64{lock.pid})

	login := make(chan raceResult, 1)
	go func() {
		resp, err := testutil.PostForm(t, srv, attacker, "/login",
			url.Values{"username": {targetUsername}, "password": {"oldpassword1"}})
		if err != nil {
			login <- raceResult{err: err}
			return
		}
		resp.Body.Close()
		login <- raceResult{status: resp.StatusCode}
	}()
	lock.waitForWaiter(t, []int64{lock.pid, resetPID})

	lock.release(t)

	r := <-reset
	require.NoError(t, r.err)
	require.Equal(t, http.StatusOK, r.status)
	l := <-login
	require.NoError(t, l.err)
	assert.Equal(t, http.StatusUnauthorized, l.status,
		"a sign-in that checked the old password must not outlive the reset that cleared it")

	n, err := s.CountUserSessions(context.Background(), target.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the target must be left with no sessions")
}

func TestLogin_SessionFromBeforeInviteResetIsRevoked(t *testing.T) {
	s := requireStore(t)
	adminUsername := testutil.UniqueUsername(t)
	targetUsername := testutil.UniqueUsername(t)
	testutil.CreateAdminUser(t, s, adminUsername, "p@ssword12")
	target := testutil.CreateLocalUser(t, s, targetUsername, "oldpassword1")

	engine := testutil.NewRouter(t, s)
	srv, _ := testutil.NewServer(t, engine)
	adminClient := newCookieClient(t)
	loginAsUser(t, srv, adminClient, adminUsername, "p@ssword12")
	user := newCookieClient(t)
	testutil.EnsureCSRFToken(t, srv, user)

	lock := lockUserRow(t, target.ID)

	login := make(chan raceResult, 1)
	go func() {
		resp, err := testutil.PostForm(t, srv, user, "/login",
			url.Values{"username": {targetUsername}, "password": {"oldpassword1"}})
		if err != nil {
			login <- raceResult{err: err}
			return
		}
		resp.Body.Close()
		login <- raceResult{status: resp.StatusCode}
	}()
	loginPID := lock.waitForWaiter(t, []int64{lock.pid})

	reset := make(chan raceResult, 1)
	go func() {
		resp, err := postJSON(t, srv, adminClient,
			"/ui/v1/rbac/users/"+url.PathEscape(targetUsername)+"/regenerate-invite", nil)
		if err != nil {
			reset <- raceResult{err: err}
			return
		}
		resp.Body.Close()
		reset <- raceResult{status: resp.StatusCode}
	}()
	lock.waitForWaiter(t, []int64{lock.pid, loginPID})

	lock.release(t)

	l := <-login
	require.NoError(t, l.err)
	assert.Equal(t, http.StatusSeeOther, l.status, "the sign-in that got the lock first must succeed")
	r := <-reset
	require.NoError(t, r.err)
	require.Equal(t, http.StatusOK, r.status)

	n, err := s.CountUserSessions(context.Background(), target.ID)
	require.NoError(t, err)
	assert.Zero(t, n, "the reset must revoke the session created just before it")

	resp, err := user.Get(srv.URL + "/ui/v1/auth/whoami")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}
