package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/iamtelescope/telescope/internal/common"
)

func decode(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var line map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &line))
	return line
}

func spanContext(sampled bool) trace.SpanContext {
	flags := trace.TraceFlags(0)
	if sampled {
		flags = trace.FlagsSampled
	}
	return trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID{1, 2, 3},
		SpanID:     trace.SpanID{4, 5, 6},
		TraceFlags: flags,
	})
}

func TestNewLogger_AddsTheRequestIDFromTheContext(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo, false).With("component", "test")
	logger.InfoContext(common.WithRequestID(context.Background(), "req-1"), "hello")
	line := decode(t, &buf)
	assert.Equal(t, "req-1", line["request_id"])
	assert.Equal(t, "test", line["component"])
}

func TestNewLogger_NoRequestIDWithoutOne(t *testing.T) {
	var buf bytes.Buffer
	NewLogger(&buf, slog.LevelInfo, false).InfoContext(context.Background(), "hello")
	assert.NotContains(t, decode(t, &buf), "request_id")
}

func TestNewLogger_TraceIDOnlyForARecordedTrace(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelInfo, false)

	logger.InfoContext(trace.ContextWithSpanContext(context.Background(), spanContext(true)), "sampled")
	line := decode(t, &buf)
	assert.Equal(t, spanContext(true).TraceID().String(), line["trace_id"])
	assert.Equal(t, spanContext(true).SpanID().String(), line["span_id"])

	buf.Reset()
	logger.InfoContext(trace.ContextWithSpanContext(context.Background(), spanContext(false)), "not sampled")
	assert.NotContains(t, decode(t, &buf), "trace_id", "an unsampled trace leads nowhere")
}

func TestNewLogger_LevelAndTextFormat(t *testing.T) {
	var buf bytes.Buffer
	logger := NewLogger(&buf, slog.LevelWarn, true)
	logger.Info("dropped")
	assert.Empty(t, buf.String())
	logger.WarnContext(common.WithRequestID(context.Background(), "req-2"), "kept")
	assert.True(t, strings.HasPrefix(buf.String(), "time="), "text format, got %q", buf.String())
	assert.Contains(t, buf.String(), "request_id=req-2")
}

func TestDurationMS(t *testing.T) {
	var buf bytes.Buffer
	NewLogger(&buf, slog.LevelInfo, false).LogAttrs(context.Background(), slog.LevelInfo, "x", DurationMS(1500*time.Microsecond))
	assert.InDelta(t, 1.5, decode(t, &buf)["duration_ms"], 1e-9)
}
