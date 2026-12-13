package middleware

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestRecovery_CatchesPanic(t *testing.T) {
	gin.SetMode(gin.TestMode)
	logger := silentLogger()

	engine := gin.New()
	engine.Use(Recovery(logger))
	engine.GET("/boom", func(c *gin.Context) { panic("intentional") })

	req := httptest.NewRequest("GET", "/boom", nil)
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)

	assert.Equal(t, http.StatusInternalServerError, w.Code)
}

func TestRecovery_LogsAtError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	engine := gin.New()
	engine.Use(Recovery(logger))
	engine.GET("/boom", func(c *gin.Context) { panic("intentional-marker-7654321") })

	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/boom", nil))

	assert.Contains(t, buf.String(), "intentional-marker-7654321",
		"recovery should log the panic value")
	assert.Contains(t, buf.String(), `"level":"ERROR"`,
		"recovery log should be at ERROR level")
}

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError}))
}
