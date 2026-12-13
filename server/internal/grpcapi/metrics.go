package grpcapi

import (
	"context"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	unary        = "unary"
	serverStream = "server_stream"
	clientStream = "client_stream"
	bidiStream   = "bidi_stream"
)

var (
	grpcStarted = observability.CounterVec(prometheus.CounterOpts{
		Name: "grpc_server_started_total",
		Help: "gRPC calls started on the server.",
	}, "grpc_type", "grpc_service", "grpc_method")
	grpcHandled = observability.CounterVec(prometheus.CounterOpts{
		Name: "grpc_server_handled_total",
		Help: "gRPC calls finished on the server, by status code.",
	}, "grpc_type", "grpc_service", "grpc_method", "grpc_code")
	grpcHandling = observability.HistogramVec(prometheus.HistogramOpts{
		Name:    "grpc_server_handling_seconds",
		Help:    "Time to finish a gRPC call on the server, by status code.",
		Buckets: prometheus.DefBuckets,
	}, "grpc_type", "grpc_service", "grpc_method", "grpc_code")
)

func splitMethod(fullMethod string) (string, string) {
	trimmed := strings.TrimPrefix(fullMethod, "/")
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		return trimmed[:i], trimmed[i+1:]
	}
	return "unknown", trimmed
}

func observe(kind, fullMethod string) func(error) {
	service, method := splitMethod(fullMethod)
	grpcStarted.WithLabelValues(kind, service, method).Inc()
	start := time.Now()
	return func(err error) {
		code := status.Code(err).String()
		grpcHandled.WithLabelValues(kind, service, method, code).Inc()
		grpcHandling.WithLabelValues(kind, service, method, code).Observe(time.Since(start).Seconds())
	}
}

func metricsUnary() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		done := observe(unary, info.FullMethod)
		resp, err := handler(ctx, req)
		done(err)
		return resp, err
	}
}

func streamKind(info *grpc.StreamServerInfo) string {
	switch {
	case info.IsClientStream && info.IsServerStream:
		return bidiStream
	case info.IsClientStream:
		return clientStream
	default:
		return serverStream
	}
}

func metricsStream() grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		done := observe(streamKind(info), info.FullMethod)
		err := handler(srv, ss)
		done(err)
		return err
	}
}
