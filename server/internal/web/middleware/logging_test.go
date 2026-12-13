package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/observability"
)

func TestLogging_EmitsAccessLine(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := observability.NewLogger(&buf, slog.LevelDebug, false)

	engine := gin.New()
	engine.Use(RequestID(), Logging(logger))
	engine.GET("/hello", func(c *gin.Context) { c.String(http.StatusTeapot, "ok") })

	req := httptest.NewRequest("GET", "/hello", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	require.NotEmpty(t, buf.String(), "logging middleware must emit a record")

	var record map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record),
		"slog output should be valid JSON")

	assert.Equal(t, "GET", record["method"])
	assert.Equal(t, "/hello", record["path"])
	assert.EqualValues(t, http.StatusTeapot, record["status"])
	assert.Equal(t, w.Header().Get(RequestIDHeader), record["request_id"], "the request id reaches the log through the context")
	assert.Contains(t, record, "duration_ms")
}
