package auth

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func validToken() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, csrfTokenBytes))
}

func TestLooksLikeCSRFToken(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"too short", "abc", false},
		{"too long", strings.Repeat("a", 100), false},
		{"right length, non-b64", strings.Repeat("!", csrfEncodedLen), false},
		{"right length, valid b64 (zero bytes)", validToken(), true},
		{"right length, valid b64 (all 'a')", strings.Repeat("a", csrfEncodedLen), true},
		{"newline in middle", validToken()[:csrfEncodedLen-1] + "\n", false},
		{"space in middle", validToken()[:csrfEncodedLen-1] + " ", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := looksLikeCSRFToken(tc.in)
			assert.Equal(t, tc.want, got, "looksLikeCSRFToken(%q)", tc.in)
		})
	}
}

func TestIsCSRFSkipPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/healthz", true},
		{"/readyz", true},
		{"/favicon.ico", true},
		{"/static/index-a1b2c3.css", true},
		{"/static/", true},
		{"/auth/assets/site-mark-dark.svg", true},
		{"/auth/assets/", true},

		{"/mcp", true},
		{"/mcp/", false},
		{"/mcp/x", false},
		{"/mcpx", false},

		{"/healthx", false},
		{"/healthz/sub", false},
		{"/static-evil/foo", false},

		{"/login", false},
		{"/signup", false},
		{"/logout", false},
		{"/sources/foo", false},
		{"/api/anything", false},
	}
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			assert.Equal(t, tc.want, isCSRFSkipPath(tc.path))
		})
	}
}

func TestIsUnsafeMethod(t *testing.T) {
	cases := []struct {
		method string
		want   bool
	}{
		{http.MethodGet, false},
		{http.MethodHead, false},
		{http.MethodOptions, false},
		{http.MethodPost, true},
		{http.MethodPut, true},
		{http.MethodPatch, true},
		{http.MethodDelete, true},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			assert.Equal(t, tc.want, isUnsafeMethod(tc.method))
		})
	}
}

func TestNewCSRFToken_Distinct(t *testing.T) {
	keys := make(map[string]struct{}, 200)
	for i := 0; i < 200; i++ {
		k := newCSRFToken()
		assert.Len(t, k, csrfEncodedLen)
		_, dup := keys[k]
		assert.False(t, dup, "duplicate token generated: %s", k)
		keys[k] = struct{}{}
	}
}

func runMW(t *testing.T) (*gin.Engine, *bool) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(newCSRFMiddleware(CookieConfig{Secure: false}, csrfOrigins{}))
	reached := new(bool)
	engine.GET("/login", func(c *gin.Context) {
		*reached = true
		c.String(http.StatusOK, "ok")
	})
	engine.POST("/login", func(c *gin.Context) {
		*reached = true
		c.String(http.StatusOK, "ok")
	})
	engine.GET("/healthz", func(c *gin.Context) {
		*reached = true
		c.String(http.StatusOK, "ok")
	})
	return engine, reached
}

func TestCSRFMiddleware_GetIssuesCookie(t *testing.T) {
	engine, reached := runMW(t)
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	require.True(t, *reached)
	resp := w.Result()
	cookie := findCookie(resp, CSRFCookieName)
	require.NotNil(t, cookie, "CSRF cookie should be set on GET")
	assert.True(t, looksLikeCSRFToken(cookie.Value))
	assert.False(t, cookie.HttpOnly,
		"CSRF cookie MUST be readable by JS — the SPA's http.js copies its value into the X-CSRFToken header on every unsafe-method request")
	assert.Equal(t, http.SameSiteLaxMode, cookie.SameSite)
}

func TestCSRFMiddleware_GetReusesValidCookie(t *testing.T) {
	engine, _ := runMW(t)
	existing := validToken()
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: existing})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	cookie := findCookie(w.Result(), CSRFCookieName)
	assert.Nil(t, cookie, "valid existing cookie must not be re-set")
}

func TestCSRFMiddleware_GetRegeneratesMalformedCookie(t *testing.T) {
	engine, _ := runMW(t)
	req := httptest.NewRequest(http.MethodGet, "/login", nil)
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: "not-valid-base64!!!"})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	cookie := findCookie(w.Result(), CSRFCookieName)
	require.NotNil(t, cookie, "malformed cookie must trigger regeneration")
	assert.True(t, looksLikeCSRFToken(cookie.Value))
}

func TestCSRFMiddleware_PostMissingCookieAndField_403(t *testing.T) {
	engine, reached := runMW(t)
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.False(t, *reached, "handler must not be reached on CSRF failure")
}

func TestCSRFMiddleware_PostCookieOnlyNoField_403(t *testing.T) {
	engine, reached := runMW(t)
	tok := validToken()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: tok})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.False(t, *reached)
}

func TestCSRFMiddleware_PostMismatch_403(t *testing.T) {
	engine, reached := runMW(t)

	cookie := newCSRFToken()
	field := newCSRFToken()
	require.NotEqual(t, cookie, field, "test setup: tokens must differ")
	body := url.Values{CSRFFormField: {field}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: cookie})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.False(t, *reached)
}

func TestCSRFMiddleware_PostMatch_PassesThrough(t *testing.T) {
	engine, reached := runMW(t)
	tok := validToken()
	body := url.Values{CSRFFormField: {tok}}.Encode()
	req := httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(&http.Cookie{Name: CSRFCookieName, Value: tok})
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.True(t, *reached, "handler must be reached on CSRF success")
}

func TestCSRFMiddleware_SkipPathNoCookieIssued(t *testing.T) {
	engine, reached := runMW(t)
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	require.True(t, *reached)
	assert.Nil(t, findCookie(w.Result(), CSRFCookieName),
		"skip-path GET must not issue CSRF cookie")
}

func TestCSRFMiddleware_OptionsBypass(t *testing.T) {
	engine, reached := runMW(t)
	req := httptest.NewRequest(http.MethodOptions, "/login", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.NotEqual(t, http.StatusForbidden, w.Code,
		"OPTIONS must bypass CSRF middleware")
	assert.False(t, *reached, "no OPTIONS handler is registered")
}

func TestCSRFMiddleware_APIPathReturnsJSON(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(newCSRFMiddleware(CookieConfig{}, csrfOrigins{}))
	engine.POST("/api/foo", func(c *gin.Context) { c.String(http.StatusOK, "ok") })

	req := httptest.NewRequest(http.MethodPost, "/api/foo", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusForbidden, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "application/json")

	assert.Contains(t, w.Body.String(), `"result":false`)
	assert.Contains(t, w.Body.String(), `"errors":["csrf token mismatch"]`)
}

func findCookie(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}
