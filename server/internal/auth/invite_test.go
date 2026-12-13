package auth

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewInviteCode_ExpiresInTheFuture(t *testing.T) {
	code, expiresAt, err := NewInviteCode()
	require.NoError(t, err)
	assert.NotEmpty(t, code)
	assert.WithinDuration(t, time.Now().UTC().Add(InviteCodeLifetime), expiresAt, time.Minute)
}

func TestNewInviteCode_DifferentEachTime(t *testing.T) {
	c1, _, err := NewInviteCode()
	require.NoError(t, err)
	c2, _, err := NewInviteCode()
	require.NoError(t, err)
	assert.NotEqual(t, c1, c2)
}

func TestVerifyInviteCode_RightCode(t *testing.T) {
	code, expiresAt, err := NewInviteCode()
	require.NoError(t, err)
	hash := HashInviteCode(code)

	assert.True(t, VerifyInviteCode(hash, expiresAt, code))
}

func TestVerifyInviteCode_WrongCode(t *testing.T) {
	code, expiresAt, err := NewInviteCode()
	require.NoError(t, err)
	hash := HashInviteCode(code)

	assert.False(t, VerifyInviteCode(hash, expiresAt, "not-the-code"))
}

func TestVerifyInviteCode_Expired(t *testing.T) {
	code, _, err := NewInviteCode()
	require.NoError(t, err)
	hash := HashInviteCode(code)

	past := time.Now().UTC().Add(-time.Minute)
	assert.False(t, VerifyInviteCode(hash, past, code), "a correct code past its expiry must not verify")
}
