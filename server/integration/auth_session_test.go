package integration

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestAuth_LoadSession_ValidPath(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sess := testutil.IssueSession(t, s, user.ID)

	gotSession, gotUser, err := auth.LoadSession(context.Background(), s, sess.ID)
	require.NoError(t, err)
	require.NotNil(t, gotSession)
	require.NotNil(t, gotUser)
	assert.Equal(t, common.HashSecret(sess.ID), gotSession.ID,
		"stored session id is the hash of the cookie key, never the raw key")
	assert.Equal(t, user.ID, gotUser.ID)
}

func TestAuth_LoadSession_MissingKey_ReturnsNilNoError(t *testing.T) {
	s := requireStore(t)
	sess, u, err := auth.LoadSession(context.Background(), s, "no-such-key-12345")
	require.NoError(t, err)
	assert.Nil(t, sess)
	assert.Nil(t, u)
}

func TestAuth_LoadSession_Expired_DeletesRow(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	rawKey := "expired-" + testutil.UniqueProviderID(t)
	expired := store.CreateSessionParams{
		ID:        common.HashSecret(rawKey),
		UserID:    user.ID,
		CreatedAt: time.Now().UTC().Add(-2 * time.Hour),
		ExpiresAt: time.Now().UTC().Add(-time.Hour),
	}
	require.NoError(t, s.CreateSession(context.Background(), expired))

	gotSess, u, err := auth.LoadSession(context.Background(), s, rawKey)
	require.NoError(t, err)
	assert.Nil(t, gotSess, "expired session must be reported as missing")
	assert.Nil(t, u)

	_, _, err = s.GetSessionWithUser(context.Background(), expired.ID)
	assert.Error(t, err, "expired session row should have been deleted")
}

func TestAuth_LoadSession_InactiveUser_TreatedAsAbsentButRowKept(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sess := testutil.IssueSession(t, s, user.ID)

	require.NoError(t, s.SetUserActive(context.Background(), user.ID, false))

	gotSession, gotUser, err := auth.LoadSession(context.Background(), s, sess.ID)
	require.NoError(t, err)
	assert.Nil(t, gotSession, "inactive user → session reported absent")
	assert.Nil(t, gotUser)

	got, _, err := s.GetSessionWithUser(context.Background(), common.HashSecret(sess.ID))
	require.NoError(t, err)
	assert.Equal(t, common.HashSecret(sess.ID), got.ID)
}

func TestAuth_CreateSession_AlwaysFreshKey(t *testing.T) {
	s := requireStore(t)
	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	keys := make(map[string]struct{})
	for i := 0; i < 10; i++ {
		sess, err := auth.CreateSession(context.Background(), s, user.ID)
		require.NoError(t, err)
		t.Cleanup(func() {
			_ = s.DeleteSession(context.Background(), common.HashSecret(sess.ID))
		})
		_, dup := keys[sess.ID]
		assert.False(t, dup, "session-fixation defense: keys must not repeat")
		keys[sess.ID] = struct{}{}
	}
}
