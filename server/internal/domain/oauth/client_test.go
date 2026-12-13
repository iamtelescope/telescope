package oauth

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuiltinClient_ReturnsOnlyToLoopback(t *testing.T) {
	client, err := BuiltinClients().Lookup(context.Background(), BuiltinClientID)
	require.NoError(t, err)

	for uri, want := range map[string]bool{
		"http://127.0.0.1/callback":             true,
		"http://127.0.0.1:53124/callback":       true,
		"http://localhost:8123/cb?x=1":          true,
		"http://[::1]:9/cb":                     true,
		"http://127.0.0.1":                      true,
		"https://127.0.0.1/callback":            false,
		"http://127.0.0.2/callback":             false,
		"http://0.0.0.0/callback":               false,
		"http://example.com/callback":           false,
		"http://localhost.example.com/callback": false,
		"http://127.0.0.1.example.com/callback": false,
		"http://user@127.0.0.1/callback":        false,
		"http://127.0.0.1/callback#fragment":    false,
		"http://127.0.0.1@example.com/callback": false,
		"custom://127.0.0.1/callback":           false,
		"//127.0.0.1/callback":                  false,
		"/callback":                             false,
		"":                                      false,
	} {
		assert.Equal(t, want, client.AllowsRedirect(uri), uri)
	}

	_, err = BuiltinClients().Lookup(context.Background(), "https://client.example/metadata.json")
	assert.ErrorIs(t, err, ErrUnknownClient)
}

func TestPKCE(t *testing.T) {
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	const challenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	assert.True(t, challengeMatches(challenge, verifier), "the example of RFC 7636, appendix B")
	assert.False(t, challengeMatches(challenge, verifier+"x"))
	assert.True(t, isChallenge(challenge))
	assert.False(t, isChallenge(challenge+"="))
	assert.False(t, isVerifier("short"))
	assert.False(t, isVerifier(verifier+" "))
}

func TestChallengeIsACanonicalDigest(t *testing.T) {
	good := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	for value, want := range map[string]bool{
		good:            true,
		good[:42] + "N": false,
		good[:42] + ".": false,
		"~" + good[1:]:  false,
		good + "A":      false,
		good[:42]:       false,
		good + "=":      false,
		"":              false,
		"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw+cM": false,
	} {
		if got := isChallenge(value); got != want {
			t.Errorf("isChallenge(%q) = %v, want %v", value, got, want)
		}
	}
}
