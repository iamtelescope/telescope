package integration

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

// A password reset ends the sessions that the old password opened: they are
// derived from it, and the cost of invalidating one is a fresh login.
//
// API tokens are deliberately left alone. They are a separate credential the
// user minted on purpose, not something the password produced, and the common
// reason to run this command is that somebody forgot their password -- taking
// their integrations down over that would be a surprise, not a safeguard.
// Revoking them is what `--revoke-tokens` is for, and that flag is the
// compromised-account case.
func TestAuth_SetUserPassword_RevokesSessionsButKeepsTokens(t *testing.T) {
	s := requireStore(t)
	ctx := t.Context()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	sess, err := auth.CreateSession(ctx, s, user.ID)
	require.NoError(t, err)

	const rawToken = "tlsc_0123456789abcdef0123456789abcdef01234567"
	_, err = s.CreateAPIToken(ctx, store.CreateAPITokenParams{UserID: user.ID, Slug: "test-token", Name: "test-token", TokenHash: common.HashSecret(rawToken), Mode: store.APITokenModeFull})
	require.NoError(t, err)

	loaded, _, err := auth.LoadSession(ctx, s, sess.ID)
	require.NoError(t, err)
	require.NotNil(t, loaded, "the session must be live before the reset, or the test proves nothing")
	_, err = s.GetAPITokenAuth(ctx, common.HashSecret(rawToken))
	require.NoError(t, err)

	newHash, err := auth.Hash("a-completely-new-password")
	require.NoError(t, err)
	require.NoError(t, s.SetUserPassword(ctx, user.ID, newHash))

	loaded, _, err = auth.LoadSession(ctx, s, sess.ID)
	require.NoError(t, err)
	assert.Nil(t, loaded, "a session created before the password reset must no longer load")

	_, err = s.GetAPITokenAuth(ctx, common.HashSecret(rawToken))
	assert.NoError(t, err,
		"an API token is not derived from the password and must survive an ordinary reset")

	tokens, _, err := s.ListAPITokensPage(ctx, store.APITokenListParams{UserID: user.ID, Window: store.Window{Limit: 200}})
	require.NoError(t, err)
	assert.Len(t, tokens, 1, "the reset must not take the user's integrations down")
}

// The recovery case: the account is known to be compromised, so the token a
// thief may already hold has to go with the password.
func TestAuth_SetUserPassword_WithTokenRevocation(t *testing.T) {
	s := requireStore(t)
	ctx := t.Context()

	user := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	const rawToken = "tlsc_89abcdef0123456789abcdef0123456789abcdef"
	_, err := s.CreateAPIToken(ctx, store.CreateAPITokenParams{UserID: user.ID, Slug: "test-token", Name: "test-token", TokenHash: common.HashSecret(rawToken), Mode: store.APITokenModeFull})
	require.NoError(t, err)

	newHash, err := auth.Hash("a-completely-new-password")
	require.NoError(t, err)

	// Both halves in one transaction: a partial lockout would leave the thief
	// holding whichever half did not land.
	require.NoError(t, s.WithTx(ctx, func(tx store.Store) error {
		if err := tx.SetUserPassword(ctx, user.ID, newHash); err != nil {
			return err
		}
		return tx.DeleteAllAPITokensByUser(ctx, user.ID)
	}))

	_, err = s.GetAPITokenAuth(ctx, common.HashSecret(rawToken))
	assert.True(t, errors.Is(err, store.ErrNotFound),
		"--revoke-tokens must leave the stolen token unusable, got %v", err)

	tokens, _, err := s.ListAPITokensPage(ctx, store.APITokenListParams{UserID: user.ID, Window: store.Window{Limit: 200}})
	require.NoError(t, err)
	assert.Empty(t, tokens)
}

func TestAuth_SetUserPassword_UnknownUserStillReportsNotFound(t *testing.T) {
	s := requireStore(t)

	hash, err := auth.Hash("irrelevant-password")
	require.NoError(t, err)

	err = s.SetUserPassword(t.Context(), 0, hash)
	assert.True(t, errors.Is(err, store.ErrNotFound),
		"rewriting the statement must not turn a missing user into a silent success, got %v", err)
}
