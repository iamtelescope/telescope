package client

import (
	"context"
	"crypto/tls"
	"log/slog"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/keepalive"
)

type Option func(*config)

type TokenSource func(ctx context.Context) (string, error)

type config struct {
	token     string
	source    TokenSource
	insecure  bool
	tls       *tls.Config
	unary     []grpc.UnaryClientInterceptor
	stream    []grpc.StreamClientInterceptor
	dial      []grpc.DialOption
	userAgent string
	logger    *slog.Logger
	keepalive bool
	retry     bool
}

func newConfig(opts []Option) *config {
	cfg := &config{}
	for _, opt := range opts {
		opt(cfg)
	}
	return cfg
}

func WithToken(token string) Option {
	return func(c *config) { c.token = token }
}

func WithTokenSource(src TokenSource) Option {
	return func(c *config) { c.source = src }
}

func WithInsecure() Option {
	return func(c *config) { c.insecure = true }
}

func WithTLSConfig(cfg *tls.Config) Option {
	return func(c *config) { c.tls = cfg }
}

func WithInterceptor(i grpc.UnaryClientInterceptor) Option {
	return func(c *config) { c.unary = append(c.unary, i) }
}

func WithStreamInterceptor(i grpc.StreamClientInterceptor) Option {
	return func(c *config) { c.stream = append(c.stream, i) }
}

func WithDialOptions(opts ...grpc.DialOption) Option {
	return func(c *config) { c.dial = append(c.dial, opts...) }
}

func WithUserAgent(ua string) Option {
	return func(c *config) { c.userAgent = ua }
}

func WithLogger(logger *slog.Logger) Option {
	return func(c *config) { c.logger = logger }
}

func WithKeepalive() Option {
	return func(c *config) { c.keepalive = true }
}

func WithRetryPolicy() Option {
	return func(c *config) { c.retry = true }
}

const (
	keepaliveTime    = 30 * time.Second
	keepaliveTimeout = 10 * time.Second
	maxResponseBytes = 32 << 20
)

func (c *config) dialOptions() []grpc.DialOption {
	var creds credentials.TransportCredentials
	switch {
	case c.insecure:
		creds = insecure.NewCredentials()
	case c.tls != nil:
		creds = credentials.NewTLS(c.tls)
	default:
		creds = credentials.NewTLS(&tls.Config{MinVersion: tls.VersionTLS12})
	}
	opts := []grpc.DialOption{
		grpc.WithTransportCredentials(creds),
		grpc.WithUserAgent(userAgent(c.userAgent)),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxResponseBytes)),
	}
	switch {
	case c.source != nil:
		opts = append(opts, grpc.WithPerRPCCredentials(bearer{source: c.source, secure: !c.insecure}))
	case c.token != "":
		opts = append(opts, grpc.WithPerRPCCredentials(bearer{token: c.token, secure: !c.insecure}))
	}

	var unary []grpc.UnaryClientInterceptor
	if c.logger != nil {
		unary = append(unary, logInterceptor(c.logger))
	}
	if c.retry {
		unary = append(unary, retryInterceptor(defaultRetry))
	}
	unary = append(unary, c.unary...)
	if len(unary) > 0 {
		opts = append(opts, grpc.WithChainUnaryInterceptor(unary...))
	}
	if len(c.stream) > 0 {
		opts = append(opts, grpc.WithChainStreamInterceptor(c.stream...))
	}
	if c.keepalive {
		opts = append(opts, grpc.WithKeepaliveParams(keepalive.ClientParameters{
			Time:                keepaliveTime,
			Timeout:             keepaliveTimeout,
			PermitWithoutStream: true,
		}))
	}
	return append(opts, c.dial...)
}

type bearer struct {
	token  string
	source TokenSource
	secure bool
}

func (b bearer) GetRequestMetadata(ctx context.Context, _ ...string) (map[string]string, error) {
	token := b.token
	if b.source != nil {
		t, err := b.source(ctx)
		if err != nil {
			return nil, err
		}
		token = t
	}
	return map[string]string{"authorization": "Bearer " + token}, nil
}

func (b bearer) RequireTransportSecurity() bool {
	return b.secure
}
