package auth

import "testing"

func TestSafeNext(t *testing.T) {
	def := DefaultPostAuthPath

	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", def},
		{"root", "/", "/"},
		{"plain path", "/sources", "/sources"},
		{"nested path", "/sources/abc/edit", "/sources/abc/edit"},
		{"with query", "/sources?filter=x", "/sources?filter=x"},
		{"with fragment", "/sources#tab", "/sources#tab"},
		{"path query fragment", "/a/b?x=1&y=2#section", "/a/b?x=1&y=2#section"},

		{"protocol-relative", "//evil.com", def},
		{"http scheme", "http://evil.com", def},
		{"https scheme", "https://evil.com", def},
		{"mailto", "mailto:victim@example.com", def},
		{"javascript", "javascript:alert(1)", def},
		{"data URI", "data:text/html,<script>alert(1)</script>", def},
		{"file URI", "file:///etc/passwd", def},

		{"space slash bypass", "/ /evil.com", def},
		{"tab bypass", "/\tevil.com", def},
		{"newline bypass", "/\nbad", def},
		{"carriage return bypass", "/\rbad", def},
		{"trailing space", "/legit ", def},
		{"leading space", " /legit", def},

		{"backslash leading", "\\evil.com", def},
		{"slash backslash", "/\\evil.com", def},
		{"backslash mid", "/safe\\evil", def},

		{"percent-encoded backslash", "/%5C/evil.com", def},
		{"percent-encoded backslash mid", "/safe%5Cevil", def},

		{"percent-encoded newline", "/foo%0Abar", def},
		{"percent-encoded null", "/foo%00bar", def},

		{"bare path", "sources", def},
		{"relative", "../etc/passwd", def},

		{"userinfo in URL", "//user:pass@evil.com", def},
		{"userinfo with scheme", "https://user@evil.com/path", def},

		{"very long path", "/" + repeat("a", 5000), "/" + repeat("a", 5000)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := SafeNext(tc.in)
			if got != tc.want {
				t.Errorf("SafeNext(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func repeat(s string, n int) string {
	b := make([]byte, 0, len(s)*n)
	for i := 0; i < n; i++ {
		b = append(b, s...)
	}
	return string(b)
}
