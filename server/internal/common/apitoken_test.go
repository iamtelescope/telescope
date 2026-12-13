package common

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsAPITokenFormat(t *testing.T) {
	good := APITokenPrefix + strings.Repeat("0a", 20)
	cases := map[string]bool{
		good:                     true,
		strings.Repeat("0a", 20): false,
		APITokenPrefix + strings.Repeat("0A", 20): false,
		APITokenPrefix + strings.Repeat("0a", 19): false,
		"xxxx_" + strings.Repeat("0a", 20):        false,
		good + "0":                                false,
	}
	for tok, want := range cases {
		assert.Equal(t, want, IsAPITokenFormat(tok), tok)
	}
	assert.Equal(t, "tlsc_0a0a0a0", APITokenDisplayPrefix(good))
}

func TestTokenKindsDoNotOverlap(t *testing.T) {
	key := APITokenPrefix + strings.Repeat("0a", 20)
	access := OAuthAccessTokenPrefix + strings.Repeat("0a", 32)
	refresh := OAuthRefreshTokenPrefix + strings.Repeat("0a", 32)

	for name, tc := range map[string]struct {
		token                string
		key, access, refresh bool
	}{
		"key":                       {key, true, false, false},
		"access":                    {access, false, true, false},
		"refresh":                   {refresh, false, false, true},
		"access as long as a key":   {OAuthAccessTokenPrefix + strings.Repeat("0a", 20), false, false, false},
		"key body with at_ in it":   {APITokenPrefix + "at_" + strings.Repeat("0", 37), false, false, false},
		"access with capitals":      {OAuthAccessTokenPrefix + strings.Repeat("0A", 32), false, false, false},
		"refresh one character off": {refresh + "0", false, false, false},
	} {
		assert.Equal(t, tc.key, IsAPITokenFormat(tc.token), name)
		assert.Equal(t, tc.access, IsOAuthAccessTokenFormat(tc.token), name)
		assert.Equal(t, tc.refresh, IsOAuthRefreshTokenFormat(tc.token), name)
	}
}
