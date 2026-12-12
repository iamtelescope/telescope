package observability

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.34.0"
)

const ServiceName = "telescope"

const otelEndpointEnv = "OTEL_EXPORTER_OTLP_ENDPOINT"

var endpointEnvs = []string{otelEndpointEnv, "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"}

func checkEndpoints() error {
	for _, name := range endpointEnvs {
		if v := os.Getenv(name); v != "" {
			if _, err := url.Parse(v); err != nil {
				return fmt.Errorf("observability: %s is not a valid URL", name)
			}
		}
	}
	return nil
}

func Setup(ctx context.Context) (func(context.Context) error, error) {
	res, err := resource.New(ctx,
		resource.WithAttributes(
			semconv.ServiceName(serviceName()),
		),

		resource.WithFromEnv(),
		resource.WithProcessRuntimeName(),
		resource.WithProcessRuntimeVersion(),
	)
	if err != nil {
		return nil, fmt.Errorf("observability: resource: %w", err)
	}

	opts := []sdktrace.TracerProviderOption{
		sdktrace.WithResource(res),
	}

	exporterConfigured := os.Getenv(otelEndpointEnv) != ""
	if exporterConfigured {
		if err := checkEndpoints(); err != nil {
			return nil, err
		}
		exp, err := otlptracehttp.New(ctx)
		if err != nil {
			return nil, fmt.Errorf("observability: otlphttp exporter: %w", err)
		}
		opts = append(opts, sdktrace.WithBatcher(exp))
	} else {
		opts = append(opts, sdktrace.WithSampler(sdktrace.NeverSample()))
	}

	tp := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(tp)

	otel.SetTextMapPropagator(propagation.TraceContext{})

	return func(shutdownCtx context.Context) error {
		if err := tp.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("observability: tracer provider shutdown: %w", err)
		}
		return nil
	}, nil
}

func Enabled() bool {
	return os.Getenv(otelEndpointEnv) != ""
}

func Endpoint() string {
	return redactEndpoint(os.Getenv(otelEndpointEnv))
}

func redactEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host}).String()
}

func serviceName() string {
	if v := os.Getenv("OTEL_SERVICE_NAME"); v != "" {
		return v
	}
	return ServiceName
}

var ErrShutdownNoop = errors.New("observability: no-op shutdown")
