package auth

import (
	"encoding/base64"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewSessionKey_Shape(t *testing.T) {
	const want = 43
	keys := make(map[string]struct{}, 1000)
	for i := 0; i < 1000; i++ {
		k, err := NewSessionKey()
		require.NoError(t, err)
		assert.Len(t, k, want, "session key length")

		b, err := base64.RawURLEncoding.DecodeString(k)
		require.NoError(t, err)
		assert.Len(t, b, 32, "decoded session key bytes")

		_, dup := keys[k]
		assert.False(t, dup, "duplicate key generated: %s", k)
		keys[k] = struct{}{}
	}
}
