package common

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

const UsernameMaxLen = 64

// SanitizeProviderUsername takes a name an identity provider supplied for its
// own purposes and makes it usable as a Telescope username. Providers are
// trusted to say who someone is, not to say it in a shape this product can
// render: a name reaches the users list, the RBAC pickers and every grant, and
// characters that hide or reorder text there are a way to look like somebody
// else.
//
// Offending runes are dropped rather than rejected -- a stray non-breaking
// space should not cost someone their login -- and the fallback is used only
// when nothing usable is left. Uniqueness is not this function's problem: two
// accounts are two rows keyed by provider subject, and a name collision is
// resolved by the caller.
func SanitizeProviderUsername(raw, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f || IsInvisibleRune(r) || isBidiControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	name := strings.TrimSpace(b.String())
	if name == "" {
		return truncateRunes(fallback, UsernameMaxLen)
	}
	return truncateRunes(name, UsernameMaxLen)
}

func isBidiControl(r rune) bool {
	switch {
	case r == 0x200e || r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e:
		return true
	case r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}

func truncateRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	out := make([]rune, 0, maxRunes)
	for _, r := range s {
		if len(out) == maxRunes {
			break
		}
		out = append(out, r)
	}
	return string(out)
}

// SafeAvatarURL keeps only an absolute http(s) URL. The value comes from an
// identity provider and is rendered as an image by every browser that shows
// the user, so the schemes that do something other than fetch a picture --
// data:, javascript:, file: -- are dropped rather than stored.
func SafeAvatarURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return trimmed
}
