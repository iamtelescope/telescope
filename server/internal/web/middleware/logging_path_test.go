package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func loggedPathFor(t *testing.T, register func(*gin.Engine), method, target string) string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	got := ""
	engine.Use(func(c *gin.Context) {
		c.Next()
		got = loggablePath(c)
	})
	register(engine)

	req := httptest.NewRequest(method, target, nil)
	engine.ServeHTTP(httptest.NewRecorder(), req)
	return got
}

func TestLoggablePath_HidesConfiguredLoginPath(t *testing.T) {
	got := loggedPathFor(t, func(e *gin.Engine) {
		e.GET("/login/:login_path", func(c *gin.Context) { c.Status(http.StatusOK) })
	}, http.MethodGet, "/login/emergency-abc123")

	if got != "/login/:login_path" {
		t.Fatalf("logged %q, want the route template; the configured path must not reach the log", got)
	}
}

func TestLoggablePath_KeepsOrdinaryPaths(t *testing.T) {
	got := loggedPathFor(t, func(e *gin.Engine) {
		e.GET("/ui/v1/sources/:slug", func(c *gin.Context) { c.Status(http.StatusOK) })
	}, http.MethodGet, "/ui/v1/sources/backend-services")

	if got != "/ui/v1/sources/backend-services" {
		t.Fatalf("logged %q, want the requested path; slugs are what make a request log useful", got)
	}
}

func TestLoggablePath_UnmatchedRouteFallsBackToRequestPath(t *testing.T) {
	got := loggedPathFor(t, func(e *gin.Engine) {}, http.MethodGet, "/nope")

	if got != "/nope" {
		t.Fatalf("logged %q, want %q", got, "/nope")
	}
}
