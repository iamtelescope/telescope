package common

import (
	"fmt"
	"net/url"
	"strings"
)

func NormalizeBasePath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" || p == "/" {
		return "", nil
	}
	if !strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("must start with %q", "/")
	}
	p = strings.TrimRight(p, "/")
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "//") {
		return "", fmt.Errorf("must not start with %q", "//")
	}
	if strings.Contains(p, "..") {
		return "", fmt.Errorf("must not contain %q", "..")
	}
	u, err := url.Parse(p)
	if err != nil {
		return "", fmt.Errorf("is not a valid URL path: %w", err)
	}
	if u.Scheme != "" || u.Host != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("must be a path only (no scheme, host, query or fragment)")
	}
	if u.Path != p {
		return "", fmt.Errorf("must not be percent-encoded")
	}
	return p, nil
}

func JoinBasePath(base, rel string) string {
	if base == "" {
		return rel
	}
	if rel == "" || rel == "/" {
		return base + "/"
	}
	if !strings.HasPrefix(rel, "/") {
		return base + "/" + rel
	}
	return base + rel
}

func BaseHref(base string) string {
	if base == "" {
		return "/"
	}
	return base + "/"
}

func CookiePath(base string) string {
	if base == "" {
		return "/"
	}
	return base
}
