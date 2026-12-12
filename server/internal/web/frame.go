package web

import (
	"net/http"
	"strings"
)

func FrameAncestors(origins []string, next http.Handler) http.Handler {
	csp := "frame-ancestors 'none'"
	deny := true
	if len(origins) > 0 {
		csp = "frame-ancestors " + strings.Join(origins, " ")
		deny = false
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		if deny {
			h.Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}
