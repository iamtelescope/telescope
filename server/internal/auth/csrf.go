package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/response"
)

const (
	CSRFCookieName = "csrftoken"

	CSRFFormField = "_csrf"

	CSRFHeaderName = "X-CSRFToken"

	CSRFContextKey = "csrf_token"

	csrfLifetime = 14 * 24 * time.Hour

	csrfTokenBytes = 32

	csrfEncodedLen = 43
)

var csrfSkipPathPrefixes = []string{
	"/static/",
	"/auth/assets/",
	"/.well-known/",
}

var csrfSkipPathExacts = map[string]struct{}{
	"/healthz":      {},
	"/readyz":       {},
	"/favicon.ico":  {},
	"/oauth/token":  {},
	"/oauth/revoke": {},

	"/oauth/device_authorization": {},
	"/mcp":                        {},
}

const csrfHeaderOnlyPrefix = "/ui/v1/"

type csrfOrigins struct {
	public  string
	trusted map[string]struct{}
}

func newCSRFOrigins(publicBaseURL string, trusted []string) csrfOrigins {
	out := csrfOrigins{trusted: map[string]struct{}{}}
	if o, ok := normalOrigin(publicBaseURL); ok {
		out.public = o
	}
	for _, raw := range trusted {
		if o, ok := normalOrigin(raw); ok {
			out.trusted[o] = struct{}{}
		}
	}
	return out
}

func defaultPort(scheme string) string {
	if scheme == "https" {
		return "443"
	}
	return "80"
}

func splitOrigin(raw string) (scheme, host, port string, ok bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return "", "", "", false
	}
	scheme = strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", "", false
	}
	host, port = strings.ToLower(u.Hostname()), u.Port()
	if host == "" {
		return "", "", "", false
	}
	if port == "" {
		port = defaultPort(scheme)
	}
	return scheme, host, port, true
}

func normalOrigin(raw string) (string, bool) {
	scheme, host, port, ok := splitOrigin(raw)
	if !ok {
		return "", false
	}
	return scheme + "://" + net.JoinHostPort(host, port), true
}

func (h *Handler) CSRFMiddleware() gin.HandlerFunc {
	return newCSRFMiddleware(h.cookieCfg, h.csrfOrigins)
}

func headerOnly(path string) bool {
	return strings.HasPrefix(path, csrfHeaderOnlyPrefix)
}

func newCSRFMiddleware(cookieCfg CookieConfig, origins csrfOrigins) gin.HandlerFunc {
	return func(c *gin.Context) {
		if isCSRFSkipPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		if isUnsafeMethod(c.Request.Method) {
			if !originAllowed(c.Request, origins) {
				writeCSRFFailure(c)
				return
			}

			cookie, _ := c.Cookie(cookieCfg.CSRFCookie())
			field := strings.TrimSpace(c.GetHeader(CSRFHeaderName))
			if !headerOnly(c.Request.URL.Path) {
				field = readCSRFField(c)
			}
			if !validateCSRFPair(cookie, field) {
				writeCSRFFailure(c)
				return
			}

			c.Set(CSRFContextKey, cookie)
			c.Next()
			return
		}

		cookie, _ := c.Cookie(cookieCfg.CSRFCookie())
		if !looksLikeCSRFToken(cookie) {
			cookie = newCSRFToken()
			setCSRFCookie(c, cookieCfg, cookie)
		}
		c.Set(CSRFContextKey, cookie)
		c.Next()
	}
}

func CSRFToken(c *gin.Context) string {
	return c.GetString(CSRFContextKey)
}

func readCSRFField(c *gin.Context) string {
	if h := strings.TrimSpace(c.GetHeader(CSRFHeaderName)); h != "" {
		return h
	}

	return c.Request.PostFormValue(CSRFFormField)
}

func originAllowed(r *http.Request, origins csrfOrigins) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if strings.EqualFold(origin, "null") {
		return false
	}
	if origin == "" {
		origin = strings.TrimSpace(r.Header.Get("Referer"))
	}
	if origin == "" {
		return true
	}
	scheme, host, port, ok := splitOrigin(origin)
	if !ok {
		return false
	}
	normal := scheme + "://" + net.JoinHostPort(host, port)
	if _, ok := origins.trusted[normal]; ok {
		return true
	}
	if origins.public != "" {
		return normal == origins.public
	}
	return normal == requestOrigin(r)
}

func requestOrigin(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host, port := r.Host, defaultPort(scheme)
	if h, p, err := net.SplitHostPort(r.Host); err == nil {
		host, port = h, p
	}
	host = strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	if host == "" {
		return ""
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

func validateCSRFPair(cookie, field string) bool {
	if !looksLikeCSRFToken(cookie) || !looksLikeCSRFToken(field) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(cookie), []byte(field)) == 1
}

func looksLikeCSRFToken(s string) bool {
	if len(s) != csrfEncodedLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			return false
		}
	}
	if _, err := base64.RawURLEncoding.DecodeString(s); err != nil {
		return false
	}
	return true
}

func newCSRFToken() string {
	b := make([]byte, csrfTokenBytes)
	if _, err := rand.Read(b); err != nil {
		panic("auth: crypto/rand failed for CSRF token: " + err.Error())
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func setCSRFCookie(c *gin.Context, cfg CookieConfig, value string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     cfg.CSRFCookie(),
		Value:    value,
		Path:     cfg.cookiePath(),
		MaxAge:   int(csrfLifetime.Seconds()),
		HttpOnly: false,
		Secure:   cfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}

func isCSRFSkipPath(path string) bool {
	if _, ok := csrfSkipPathExacts[path]; ok {
		return true
	}
	for _, p := range csrfSkipPathPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func isUnsafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	default:
		return true
	}
}

func writeCSRFFailure(c *gin.Context) {
	path := c.Request.URL.Path
	if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/ui/") || !acceptsHTML(c.Request) {
		c.AbortWithStatusJSON(http.StatusForbidden,
			response.New().MarkFailedMessage("csrf token mismatch"))
		return
	}
	c.Status(http.StatusForbidden)
	c.Header("Content-Type", "text/html; charset=utf-8")
	_, _ = c.Writer.WriteString(`<!doctype html>
<html><head><meta charset="utf-8"><title>Telescope</title></head>
<body style="font-family:system-ui;max-width:30rem;margin:4rem auto;padding:0 1rem">
<h1>Forbidden</h1>
<p>The CSRF token did not match. Reload the page and try again.</p>
</body></html>`)
	c.Abort()
}
