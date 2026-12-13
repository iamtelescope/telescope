package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestSetUserPassword_HappyPath(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "oldpassword1")

	newHash, err := auth.Hash("newpassword2")
	require.NoError(t, err)
	require.NoError(t, s.SetUserPassword(ctx, user.ID, newHash))

	reloaded, err := s.GetUserByUsername(ctx, user.Username)
	require.NoError(t, err)
	require.NotNil(t, reloaded.PasswordHash)

	okNew, err := auth.Verify(*reloaded.PasswordHash, "newpassword2")
	require.NoError(t, err)
	assert.True(t, okNew, "new password must verify against the updated hash")

	okOld, err := auth.Verify(*reloaded.PasswordHash, "oldpassword1")
	require.NoError(t, err)
	assert.False(t, okOld, "old password must no longer verify")
}

func TestSetUserPassword_UnknownID(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	hash, err := auth.Hash("whatever12")
	require.NoError(t, err)

	err = s.SetUserPassword(ctx, 9_999_999, hash)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

func TestSetUserPassword_NonLocalUserRejected(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()

	providerID := testutil.UniqueProviderID(t)
	gh, err := s.CreateUser(ctx, store.CreateUserParams{
		Username:       testutil.UniqueUsername(t),
		FirstName:      "GitHub User",
		Provider:       "github",
		ProviderUserID: &providerID,
		IsActive:       true,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(ctx, gh.ID) })

	hash, err := auth.Hash("password12")
	require.NoError(t, err)

	err = s.SetUserPassword(ctx, gh.ID, hash)
	assert.ErrorIs(t, err, store.ErrNotFound)

	reloaded, err := s.GetUserByUsername(ctx, gh.Username)
	require.NoError(t, err)
	assert.Nil(t, reloaded.PasswordHash, "external-IDP user must remain without a password hash")
}
