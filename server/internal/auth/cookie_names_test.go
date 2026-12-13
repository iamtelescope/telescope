package auth

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
)

func TestCookieConfig_NameAndPath(t *testing.T) {
	plain := CookieConfig{BasePath: "/telescope"}
	assert.Equal(t, "sessionid", plain.SessionCookie(), "plain http keeps the old name")
	assert.Equal(t, "/telescope/x", plain.Path("/telescope/x"))

	root := CookieConfig{Secure: true}
	assert.Equal(t, "__Host-sessionid", root.SessionCookie())
	assert.Equal(t, "__Host-csrftoken", root.CSRFCookie())
	assert.Equal(t, "/", root.Path("/login/oidc/kc"), "__Host- needs Path=/")

	a := CookieConfig{Secure: true, BasePath: "/telescope"}
	b := CookieConfig{Secure: true, BasePath: "/other"}
	assert.True(t, strings.HasPrefix(a.SessionCookie(), "__Host-sessionid-"))
	assert.NotEqual(t, a.SessionCookie(), b.SessionCookie(),
		"two installations under different base paths of one host keep their own sessions")
	assert.NotEqual(t, a.SessionCookie(), root.SessionCookie())
	assert.Equal(t, a.SessionCookie(), CookieConfig{Secure: true, BasePath: "/telescope"}.SessionCookie(), "stable across restarts")
}

func setCookieOf(t *testing.T, resp *http.Response, name string) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no Set-Cookie %q in %v", name, resp.Header.Values("Set-Cookie"))
	return nil
}

func TestSessionCookie_SecureIsAHostCookie(t *testing.T) {
	cfg := CookieConfig{Secure: true, BasePath: "/telescope"}
	w := httptest.NewRecorder()
	SetSessionCookie(w, cfg, "key", time.Hour)
	c := setCookieOf(t, w.Result(), cfg.SessionCookie())
	assert.Equal(t, "/", c.Path)
	assert.True(t, c.Secure)
	assert.Empty(t, c.Domain)
	assert.True(t, c.HttpOnly)
}

func TestSessionMiddleware_IgnoresACookieWithoutThePrefix(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := CookieConfig{Secure: true}
	engine := gin.New()
	engine.Use(newSessionMiddleware(nil, slog.New(slog.DiscardHandler), cfg))
	signedIn := false
	engine.GET("/x", func(c *gin.Context) {
		_, signedIn = common.UserInfoFromContext(c.Request.Context())
		c.Status(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.AddCookie(&http.Cookie{Name: SessionCookieName, Value: validToken()})
	w := httptest.NewRecorder()
	require.NotPanics(t, func() { engine.ServeHTTP(w, req) },
		"a sessionid planted by a sibling domain is never looked up")
	assert.Equal(t, http.StatusOK, w.Code)
	assert.False(t, signedIn)
}

func TestCSRF_SecureUsesTheHostCookieOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := CookieConfig{Secure: true}
	engine := gin.New()
	engine.Use(newCSRFMiddleware(cfg, csrfOrigins{}))
	engine.GET("/page", func(c *gin.Context) { c.Status(http.StatusOK) })
	engine.POST("/ui/v1/x", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	engine.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/page", nil))
	c := setCookieOf(t, w.Result(), "__Host-csrftoken")
	assert.Equal(t, "/", c.Path)
	assert.True(t, c.Secure)
	assert.False(t, c.HttpOnly, "the SPA reads it")

	tok := validToken()
	post := func(name string) int {
		req := httptest.NewRequest(http.MethodPost, "/ui/v1/x", nil)
		req.AddCookie(&http.Cookie{Name: name, Value: tok})
		req.Header.Set(CSRFHeaderName, tok)
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w.Code
	}
	assert.Equal(t, http.StatusForbidden, post(CSRFCookieName), "a csrftoken planted by a sibling domain does not count")
	assert.Equal(t, http.StatusOK, post("__Host-csrftoken"))
}
