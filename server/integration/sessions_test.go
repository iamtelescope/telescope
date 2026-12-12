package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestStore_CreateAndGetSession(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	now := time.Now().UTC()
	sess := store.CreateSessionParams{
		ID:         "test-session-id-" + testutil.UniqueProviderID(t),
		UserID:     user.ID,
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
		LastSeenAt: now,
	}
	require.NoError(t, s.CreateSession(context.Background(), sess))
	t.Cleanup(func() {
		_ = s.DeleteSession(context.Background(), sess.ID)
	})

	gotSession, gotUser, err := s.GetSessionWithUser(context.Background(), sess.ID)
	require.NoError(t, err)
	assert.Equal(t, sess.ID, gotSession.ID)
	assert.Equal(t, user.ID, gotSession.UserID)
	assert.Equal(t, user.Username, gotUser.Username, "joined user fields populated")
}

func TestStore_GetSession_NotFound(t *testing.T) {
	s := requireStore(t)
	_, _, err := s.GetSessionWithUser(context.Background(), "no-such-session")
	require.Error(t, err)
	assert.True(t, errors.Is(err, store.ErrNotFound))
}

func TestStore_DeleteSession_Idempotent(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sess := testutil.IssueSession(t, s, user.ID)

	id := common.HashSecret(sess.ID)

	require.NoError(t, s.DeleteSession(context.Background(), id))

	require.NoError(t, s.DeleteSession(context.Background(), id))

	_, _, err := s.GetSessionWithUser(context.Background(), id)
	assert.True(t, errors.Is(err, store.ErrNotFound))
}

func TestStore_DeleteExpiredSessions(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	now := time.Now().UTC()
	expired := store.CreateSessionParams{
		ID: "exp-" + testutil.UniqueProviderID(t), UserID: user.ID,
		CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: now.Add(-time.Hour), LastSeenAt: now.Add(-2 * time.Hour),
	}
	fresh := store.CreateSessionParams{
		ID: "fr-" + testutil.UniqueProviderID(t), UserID: user.ID,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeenAt: now,
	}
	require.NoError(t, s.CreateSession(context.Background(), expired))
	require.NoError(t, s.CreateSession(context.Background(), fresh))
	t.Cleanup(func() {
		_ = s.DeleteSession(context.Background(), expired.ID)
		_ = s.DeleteSession(context.Background(), fresh.ID)
	})

	n, err := s.DeleteExpiredSessions(context.Background(), now)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, n, int64(1), "at least the expired session should be deleted")

	_, _, err = s.GetSessionWithUser(context.Background(), expired.ID)
	assert.True(t, errors.Is(err, store.ErrNotFound), "expired session removed")

	_, _, err = s.GetSessionWithUser(context.Background(), fresh.ID)
	assert.NoError(t, err, "fresh session preserved")
}

func TestStore_FKCascade_DeleteUserDeletesSessions(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sess := testutil.IssueSession(t, s, user.ID)

	require.NoError(t, s.DeleteUser(context.Background(), user.ID))

	_, _, err := s.GetSessionWithUser(context.Background(), common.HashSecret(sess.ID))
	assert.True(t, errors.Is(err, store.ErrNotFound),
		"session row should be cascade-deleted (FK ON DELETE CASCADE)")
}
