package auth

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHashVerify_Roundtrip(t *testing.T) {
	cases := []string{
		"hello",
		"hunter2",
		"a password with spaces",
		"unicodè-pässwørd-🔐",
		strings.Repeat("x", 200),
	}
	for _, p := range cases {
		t.Run(p, func(t *testing.T) {
			h, err := Hash(p)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(h, "$argon2id$v=19$"), "PHC prefix wrong: %s", h)

			ok, err := Verify(h, p)
			require.NoError(t, err)
			assert.True(t, ok, "Verify(Hash(p), p) should be true")
		})
	}
}

func TestVerify_WrongPassword(t *testing.T) {
	h, err := Hash("right")
	require.NoError(t, err)
	ok, err := Verify(h, "wrong")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestVerify_DifferentHashesForSamePassword(t *testing.T) {
	h1, err := Hash("same")
	require.NoError(t, err)
	h2, err := Hash("same")
	require.NoError(t, err)
	assert.NotEqual(t, h1, h2, "two Hash calls should produce different outputs (salt should differ)")

	ok, err := Verify(h1, "same")
	require.NoError(t, err)
	assert.True(t, ok)
	ok, err = Verify(h2, "same")
	require.NoError(t, err)
	assert.True(t, ok)
}

func TestVerify_MalformedHash(t *testing.T) {
	cases := []struct {
		name string
		in   string
	}{
		{"empty", ""},
		{"just prefix", "$argon2id$"},
		{"wrong algo", "$argon2i$v=19$m=64,t=2,p=1$saltsalt$keykey"},
		{"missing version", "$argon2id$$m=64,t=2,p=1$saltsalt$keykey"},
		{"unsupported version", "$argon2id$v=99$m=64,t=2,p=1$saltsalt$keykey"},
		{"bad params", "$argon2id$v=19$XXXX$saltsalt$keykey"},
		{"bad salt b64", "$argon2id$v=19$m=64,t=2,p=1$!!!notb64!!!$keykey"},
		{"bad hash b64", "$argon2id$v=19$m=64,t=2,p=1$c2FsdHNhbHQ$!!!notb64!!!"},
		{"truncated", "$argon2id$v=19$m=64,t=2"},
		{"too many fields", "$argon2id$v=19$m=64,t=2,p=1$salt$hash$extra"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, err := Verify(tc.in, "anything")
			assert.False(t, ok, "malformed hash should never verify")
			assert.Error(t, err, "malformed hash should return an error")
		})
	}
}

func TestDummyHash_IsValid(t *testing.T) {
	require.NotEmpty(t, dummyHash, "dummyHash should be initialized")
	assert.True(t, strings.HasPrefix(dummyHash, "$argon2id$v=19$"))

	ok, err := Verify(dummyHash, "definitely-not-the-seed")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestVerifyDummy_DoesNotPanic(t *testing.T) {
	VerifyDummy("any")
	VerifyDummy("")
}
