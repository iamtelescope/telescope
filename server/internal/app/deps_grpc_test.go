package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/config"
)

var discardLogger = slog.New(slog.NewTextHandler(io.Discard, nil))

func grpcConfig(addr string) config.Config {
	return config.Config{GRPC: config.GRPCConfig{Addr: &addr}}
}

func TestBuildGRPCServer_EmptyAddrTurnsItOff(t *testing.T) {
	srv, err := buildGRPCServer(grpcConfig(""), nil, grpcServices{}, discardLogger)
	require.NoError(t, err)
	assert.Nil(t, srv)
}

func TestBuildGRPCServer_BusyPortStopsTheStart(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = lis.Close() })

	_, err = buildGRPCServer(grpcConfig(lis.Addr().String()), nil, grpcServices{}, discardLogger)
	assert.Error(t, err, "a port already taken must fail the start rather than run without gRPC")
}

func TestBuildGRPCServer_UnreadableTLSStopsTheStart(t *testing.T) {
	cfg := grpcConfig("127.0.0.1:0")
	cfg.GRPC.TLS = config.GRPCTLSConfig{CertFile: "/nonexistent/cert.pem", KeyFile: "/nonexistent/key.pem"}
	_, err := buildGRPCServer(cfg, nil, grpcServices{}, discardLogger)
	assert.ErrorContains(t, err, "grpc tls")
}

func TestBuildGRPCServer_ListensAndStops(t *testing.T) {
	srv, err := buildGRPCServer(grpcConfig("127.0.0.1:0"), nil, grpcServices{}, discardLogger)
	require.NoError(t, err)
	require.NotNil(t, srv)
	go func() { _ = srv.Serve() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	assert.NoError(t, ctx.Err(), "an idle server stops gracefully, well inside the deadline")
}
