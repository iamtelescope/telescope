package grpcapi

import (
	"context"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestMetrics_CountCallsByServiceMethodAndCode(t *testing.T) {
	info := &grpc.UnaryServerInfo{FullMethod: "/telescope.v1.MetricsTestService/Get"}
	handled := func(code string) float64 {
		var m dto.Metric
		require.NoError(t, grpcHandled.WithLabelValues(unary, "telescope.v1.MetricsTestService", "Get", code).Write(&m))
		return m.GetCounter().GetValue()
	}
	okBefore, deniedBefore := handled("OK"), handled("PermissionDenied")

	_, _ = metricsUnary()(context.Background(), nil, info, func(context.Context, any) (any, error) { return nil, nil })
	_, _ = metricsUnary()(context.Background(), nil, info, func(context.Context, any) (any, error) {
		return nil, status.Error(codes.PermissionDenied, "no")
	})

	assert.Equal(t, okBefore+1, handled("OK"))
	assert.Equal(t, deniedBefore+1, handled("PermissionDenied"))
	var m dto.Metric
	require.NoError(t, grpcHandling.WithLabelValues(unary, "telescope.v1.MetricsTestService", "Get", "PermissionDenied").(prometheus.Metric).Write(&m))
	assert.EqualValues(t, 1, m.GetHistogram().GetSampleCount(), "the duration is kept per code too")
}

func TestMetrics_StreamKind(t *testing.T) {
	assert.Equal(t, serverStream, streamKind(&grpc.StreamServerInfo{IsServerStream: true}))
	assert.Equal(t, clientStream, streamKind(&grpc.StreamServerInfo{IsClientStream: true}))
	assert.Equal(t, bidiStream, streamKind(&grpc.StreamServerInfo{IsClientStream: true, IsServerStream: true}))
}
