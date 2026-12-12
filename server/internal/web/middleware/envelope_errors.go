package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

func EnvelopeErrors(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		if !shouldInspectEnvelope(path) {
			c.Next()
			return
		}

		bw := &bodyCapture{
			ResponseWriter: c.Writer,
			buf:            &bytes.Buffer{},
			cap:            envelopeInspectionCap,
		}
		c.Writer = bw

		c.Next()

		if len(c.Errors) > 0 {
			logHandlerErrors(c, logger)
		}

		if c.Writer.Status() != 200 {
			return
		}

		if bw.skipped {
			return
		}
		logIfEnvelopeError(c, logger, bw.buf.Bytes())
	}
}

const envelopeInspectionCap = 16 * 1024

func shouldInspectEnvelope(path string) bool {
	return strings.HasPrefix(path, "/ui/v1/")
}

type envelopeShape struct {
	Result     bool     `json:"result"`
	Errors     []string `json:"errors"`
	Validation struct {
		Result bool `json:"result"`
	} `json:"validation"`
}

func logIfEnvelopeError(c *gin.Context, logger *slog.Logger, body []byte) {
	var env envelopeShape
	if err := json.Unmarshal(body, &env); err != nil {
		return
	}
	hasErrors := len(env.Errors) > 0
	hasValidation := !env.Validation.Result
	if !hasErrors && !hasValidation {
		return
	}
	attrs := []slog.Attr{
		slog.String("method", c.Request.Method),
		slog.String("path", c.Request.URL.Path),
	}
	if hasErrors {
		attrs = append(attrs, slog.Any("errors", env.Errors))
	}
	if hasValidation {
		attrs = append(attrs, slog.Bool("validation_failed", true))
	}
	logger.LogAttrs(c.Request.Context(), slog.LevelWarn, "envelope error", attrs...)
}

func logHandlerErrors(c *gin.Context, logger *slog.Logger) {
	attrs := []slog.Attr{
		slog.String("method", c.Request.Method),
		slog.String("path", c.Request.URL.Path),
		slog.String("error", c.Errors.String()),
	}
	logger.LogAttrs(c.Request.Context(), slog.LevelWarn, "handler error", attrs...)
}

type bodyCapture struct {
	gin.ResponseWriter
	buf     *bytes.Buffer
	cap     int
	skipped bool
}

func (b *bodyCapture) Unwrap() http.ResponseWriter { return b.ResponseWriter }

func (b *bodyCapture) Write(p []byte) (int, error) {
	if !b.skipped {
		if b.buf.Len()+len(p) > b.cap {
			b.skipped = true
		} else {
			b.buf.Write(p)
		}
	}
	return b.ResponseWriter.Write(p)
}

func (b *bodyCapture) WriteString(s string) (int, error) {
	if !b.skipped {
		if b.buf.Len()+len(s) > b.cap {
			b.skipped = true
		} else {
			b.buf.WriteString(s)
		}
	}
	return b.ResponseWriter.WriteString(s)
}
