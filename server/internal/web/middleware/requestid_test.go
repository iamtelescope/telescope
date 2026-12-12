package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
)

func TestIsValidRequestID(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"empty", "", false},
		{"alnum", "abc123", true},
		{"with dash", "abc-123", true},
		{"with underscore", "abc_123", true},
		{"with dot", "v1.2.3", true},
		{"too long", strings.Repeat("a", 129), false},
		{"max length", strings.Repeat("a", 128), true},
		{"crlf injection", "ok\r\nSet-Cookie: x=y", false},
		{"newline", "abc\n", false},
		{"space", "ab cd", false},
		{"unicode", "abc😀", false},
		{"semicolon", "abc;def", false},
		{"slash", "abc/def", false},
		{"colon", "abc:def", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, common.ValidRequestID(tc.in))
		})
	}
}

func TestRequestID_GeneratesWhenAbsent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestID())
	var captured string
	engine.GET("/", func(c *gin.Context) {
		captured = c.GetString(RequestIDContextKey)
		c.String(http.StatusOK, "ok")
	})

	req := httptest.NewRequest("GET", "/", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	require.NotEmpty(t, captured, "request id should be set in context")
	assert.Equal(t, captured, w.Header().Get(RequestIDHeader), "response header should match context")
	assert.Len(t, captured, 32, "generated id should be 32 hex chars (16 bytes)")
}

func TestRequestID_ReusesValidClientHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestID())
	var captured string
	engine.GET("/", func(c *gin.Context) {
		captured = c.GetString(RequestIDContextKey)
		c.String(http.StatusOK, "ok")
	})

	clientID := "client-supplied-trace.42"
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(RequestIDHeader, clientID)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, clientID, captured)
	assert.Equal(t, clientID, w.Header().Get(RequestIDHeader))
}

func TestRequestID_ReplacesInvalidClientHeader(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(RequestID())
	var captured string
	engine.GET("/", func(c *gin.Context) {
		captured = c.GetString(RequestIDContextKey)
		c.String(http.StatusOK, "ok")
	})

	bad := "evil\r\nSet-Cookie: x=y"
	req := httptest.NewRequest("GET", "/", nil)
	req.Header.Set(RequestIDHeader, bad)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.NotEqual(t, bad, captured, "invalid client id must NOT be reused")
	assert.NotContains(t, w.Header().Get(RequestIDHeader), "\r")
	assert.NotContains(t, w.Header().Get(RequestIDHeader), "\n")
}
