package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLooksLikeSessionKey(t *testing.T) {
	validKey := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(i % 256)
		}
		return base64.RawURLEncoding.EncodeToString(b)
	}

	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"too short", "abc", false},
		{"too long", strings.Repeat("a", 100), false},
		{"right length, non-b64", strings.Repeat("!", 43), false},
		{"right length, valid b64", validKey(32), true},
		{"right length, b64 with padding (not raw)", strings.Repeat("a", 43), true},
		{"newline embedded", validKey(32)[:42] + "\n", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := looksLikeSessionKey(tc.in)
			assert.Equal(t, tc.want, got, "looksLikeSessionKey(%q)", tc.in)
		})
	}
}

func TestIsPublicPath(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{"login exact", "/login", true},
		{"signup exact", "/signup", true},
		{"logout exact", "/logout", true},
		{"favicon", "/favicon.ico", true},
		{"health", "/healthz", true},
		{"readiness", "/readyz", true},

		{"static asset", "/static/index-a1b2c3.css", true},
		{"static root", "/static/", true},

		{"login child", "/login/admin/settings", false},
		{"signup child", "/signup/anything", false},
		{"logout child", "/logout/foo", false},
		{"login trailing slash", "/login/", false},

		{"loginx", "/loginx", false},
		{"login dot", "/login.html", false},
		{"static-evil", "/static-evil/foo", false},

		{"sources", "/sources", false},
		{"api", "/api/foo", false},
		{"root", "/", false},
		{"empty", "", false},

		{"login uppercase", "/Login", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := isPublicPath(tc.path)
			assert.Equal(t, tc.want, got, "isPublicPath(%q)", tc.path)
		})
	}
}

func TestAcceptsHTML(t *testing.T) {
	mk := func(accept string) *http.Request {
		r := httptest.NewRequest("GET", "/", nil)
		if accept != "" {
			r.Header.Set("Accept", accept)
		}
		return r
	}
	cases := []struct {
		name   string
		accept string
		want   bool
	}{
		{"empty", "", true},
		{"html only", "text/html", true},
		{"html with q", "text/html;q=0.9", true},
		{"html and others", "text/html, application/xml", true},
		{"wildcard", "*/*", true},
		{"json only", "application/json", false},
		{"specific other", "image/png", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := acceptsHTML(mk(tc.accept))
			assert.Equal(t, tc.want, got)
		})
	}
}
