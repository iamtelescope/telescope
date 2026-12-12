package observability

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
)

const (
	testTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	testTraceID     = "4bf92f3577b34da6a3ce929d0e0e4736"
	testBaggage     = "tenant=acme,user=alice"
)

func setupTracing(t *testing.T) {
	t.Helper()
	t.Setenv(otelEndpointEnv, "")
	prev, prevTP := otel.GetTextMapPropagator(), otel.GetTracerProvider()
	shutdown, err := Setup(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = shutdown(context.Background())
		otel.SetTextMapPropagator(prev)
		otel.SetTracerProvider(prevTP)
	})
}

func TestSetup_PropagatesTraceContextOnly(t *testing.T) {
	setupTracing(t)
	assert.ElementsMatch(t, []string{"traceparent", "tracestate"}, otel.GetTextMapPropagator().Fields())
}

func TestSetup_HTTPHandlerSeesNoBaggage(t *testing.T) {
	setupTracing(t)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(otelgin.Middleware(ServiceName))
	var members int
	var traceID string
	r.GET("/x", func(c *gin.Context) {
		members = baggage.FromContext(c.Request.Context()).Len()
		traceID = trace.SpanContextFromContext(c.Request.Context()).TraceID().String()
	})

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set("traceparent", testTraceparent)
	req.Header.Set("baggage", testBaggage)
	r.ServeHTTP(httptest.NewRecorder(), req)

	assert.Equal(t, 0, members)
	assert.Equal(t, testTraceID, traceID, "the trace context still comes through")
}

func TestSetup_GRPCHandlerSeesNoBaggage(t *testing.T) {
	setupTracing(t)
	h := otelgrpc.NewServerHandler()
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(
		"traceparent", testTraceparent,
		"baggage", testBaggage,
	))
	ctx = h.TagRPC(ctx, &stats.RPCTagInfo{FullMethodName: "/telescope.v1.Test/Call"})

	assert.Equal(t, 0, baggage.FromContext(ctx).Len())
	assert.Equal(t, testTraceID, trace.SpanContextFromContext(ctx).TraceID().String())
}

func TestRedactEndpoint(t *testing.T) {
	const raw = "http://audit-obs-user:OBS_PASSWORD_SENTINEL@127.0.0.1:9/OBS_PATH_SENTINEL?token=OBS_QUERY_SENTINEL#frag"
	got := redactEndpoint(raw)
	assert.Equal(t, "http://127.0.0.1:9", got)
	for _, secret := range []string{"audit-obs-user", "OBS_PASSWORD_SENTINEL", "OBS_PATH_SENTINEL", "OBS_QUERY_SENTINEL", "frag"} {
		assert.NotContains(t, got, secret)
	}

	assert.Equal(t, "https://otel.example.com", redactEndpoint("https://otel.example.com"))
	assert.Equal(t, "https://[::1]:4318", redactEndpoint("https://[::1]:4318/v1/traces"))
	for _, bad := range []string{"", "otel:4318", "127.0.0.1:4318/OBS_PATH_SENTINEL", "http://%zz", "/OBS_PATH_SENTINEL?token=OBS_QUERY_SENTINEL", "http:///OBS_PATH_SENTINEL"} {
		assert.Equal(t, "", redactEndpoint(bad), bad)
	}
}

func TestEndpoint_ReadsTheEnvironment(t *testing.T) {
	t.Setenv(otelEndpointEnv, "http://u:p@collector:4318/x?token=y")
	assert.Equal(t, "http://collector:4318", Endpoint())
}

const leakyEndpoint = "http://audit:OBS_PASSWORD@127.0.0.1:9/OBS_PATH%zz?token=OBS_QUERY"

func captureOTelLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	otel.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { otel.SetLogger(logr.Discard()) })
	return &buf
}

func assertNoSecrets(t *testing.T, text string) {
	t.Helper()
	for _, secret := range []string{"OBS_PASSWORD", "OBS_PATH", "OBS_QUERY"} {
		assert.NotContains(t, text, secret)
	}
}

func TestSetup_MalformedEndpointLeaksNothing(t *testing.T) {
	for _, tc := range []struct{ endpoint, traces string }{
		{leakyEndpoint, ""},
		{"http://collector:4318", leakyEndpoint},
	} {
		t.Setenv(otelEndpointEnv, tc.endpoint)
		t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", tc.traces)
		logged := captureOTelLog(t)

		_, err := Setup(context.Background())
		require.Error(t, err)
		assert.Contains(t, err.Error(), "is not a valid URL")
		assertNoSecrets(t, err.Error())
		assertNoSecrets(t, logged.String())
	}
}

func TestOTelLogsAMalformedEndpointUnchecked(t *testing.T) {
	t.Setenv(otelEndpointEnv, leakyEndpoint)
	logged := captureOTelLog(t)
	exp, err := otlptracehttp.New(context.Background())
	if err == nil {
		_ = exp.Shutdown(context.Background())
	}
	assert.Contains(t, logged.String(), "OBS_PASSWORD",
		"the exporter logs the raw value itself, which is why Setup checks it first")
}
