package app

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/mcpapi"
)

type mcpCtxKey struct{}

func TestMCPAuthenticate_OnlyARefusedTokenIsInvalid(t *testing.T) {
	base := context.Background()
	authed := context.WithValue(base, mcpCtxKey{}, "caller")
	boom := errors.New("database is away")

	for _, refused := range []error{auth.ErrTokenMalformed, auth.ErrTokenUnknown, auth.ErrTokenExpired, auth.ErrTokenOwnerDisabled, auth.ErrTokenAudience} {
		ctx, err := mcpAuthenticate(func(ctx context.Context, _ string) (context.Context, error) { return authed, refused })(base, "t")
		require.ErrorIs(t, err, mcpapi.ErrInvalidToken, refused.Error())
		assert.Nil(t, ctx.Value(mcpCtxKey{}), "a refused token leaves no caller behind")
	}

	_, err := mcpAuthenticate(func(ctx context.Context, _ string) (context.Context, error) { return ctx, boom })(base, "t")
	require.ErrorIs(t, err, boom)
	assert.NotErrorIs(t, err, mcpapi.ErrInvalidToken, "a failed lookup must not look like a bad token")

	ctx, err := mcpAuthenticate(func(ctx context.Context, _ string) (context.Context, error) { return authed, nil })(base, "t")
	require.NoError(t, err)
	assert.Equal(t, "caller", ctx.Value(mcpCtxKey{}))
}
