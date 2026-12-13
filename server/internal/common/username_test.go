package common

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
)

func TestSanitizeProviderUsername(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{name: "ordinary name is untouched", raw: "alice", want: "alice"},
		{name: "an email is a fine username", raw: "alice@acme.example", want: "alice@acme.example"},
		{name: "surrounding whitespace goes", raw: "  alice\t", want: "alice"},
		{name: "control characters are dropped", raw: "al\x00ice\n", want: "alice"},
		{name: "zero-width characters are dropped", raw: "al​ice", want: "alice"},
		{name: "a right-to-left override cannot reorder the name", raw: "ali‮cexe", want: "alicexe"},
		{name: "non-breaking space does not pass as a space", raw: "al ice", want: "alice"},
		{name: "nothing usable falls back", raw: "​​", want: "oidc-sub-1"},
		{name: "empty falls back", raw: "   ", want: "oidc-sub-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, SanitizeProviderUsername(tc.raw, "oidc-sub-1"))
		})
	}
}

func TestSanitizeProviderUsername_Truncates(t *testing.T) {
	long := strings.Repeat("a", UsernameMaxLen*10)
	got := SanitizeProviderUsername(long, "fallback")
	assert.Equal(t, UsernameMaxLen, utf8.RuneCountInString(got),
		"a provider may hand over any length; the column and every screen below expect a username")

	// Counted in runes, not bytes: a name of multi-byte characters must not be
	// cut to a quarter of its allowance, nor split a character in half.
	wide := strings.Repeat("Ж", UsernameMaxLen*2)
	got = SanitizeProviderUsername(wide, "fallback")
	assert.Equal(t, UsernameMaxLen, utf8.RuneCountInString(got))
	assert.True(t, utf8.ValidString(got))
}

func TestSanitizeProviderUsername_FallbackIsAlsoBounded(t *testing.T) {
	got := SanitizeProviderUsername("", strings.Repeat("s", UsernameMaxLen*3))
	assert.Equal(t, UsernameMaxLen, utf8.RuneCountInString(got),
		"the fallback is built from a provider subject, which is no shorter by nature")
}
