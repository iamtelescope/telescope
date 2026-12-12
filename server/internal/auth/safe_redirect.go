package auth

import (
	"net/url"
	"strings"
	"unicode"

	"github.com/iamtelescope/telescope/internal/common"
)

const DefaultPostAuthPath = "/"

func SafeNext(raw string) string {
	return SafeNextWithBase(raw, "")
}

func SafeNextWithBase(raw, basePath string) string {
	fallback := common.JoinBasePath(basePath, DefaultPostAuthPath)
	if raw == "" {
		return fallback
	}

	for _, r := range raw {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\' {
			return fallback
		}
	}

	u, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	if u.Scheme != "" || u.Host != "" || u.Opaque != "" || u.User != nil {
		return fallback
	}
	if !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") {
		return fallback
	}

	for _, r := range u.Path {
		if unicode.IsControl(r) || r == '\\' {
			return fallback
		}
	}

	out := u.Path
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		out += "#" + u.Fragment
	}
	return out
}
