package grpcapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/observability"
)

var discard = slog.New(slog.NewTextHandler(io.Discard, nil))

func incoming(values ...string) context.Context {
	md := metadata.MD{}
	for _, v := range values {
		md.Append(authorizationKey, v)
	}
	return metadata.NewIncomingContext(context.Background(), md)
}

func TestBearerToken(t *testing.T) {
	cases := map[string]struct {
		ctx    context.Context
		token  string
		reason string
	}{
		"bearer":           {incoming("Bearer tlsc_abc"), "tlsc_abc", ""},
		"case-insensitive": {incoming("bearer tlsc_abc"), "tlsc_abc", ""},
		"token scheme":     {incoming("Token tlsc_abc"), "", "authorization scheme is not Bearer"},
		"empty value":      {incoming("Bearer "), "", "empty bearer token"},
		"two values":       {incoming("Bearer a", "Bearer b"), "", "more than one authorization header"},
		"no header":        {incoming(), "", "no authorization header"},
		"no metadata":      {context.Background(), "", "no authorization header"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			token, reason := bearerTokenReason(tc.ctx)
			assert.Equal(t, tc.reason, reason)
			assert.Equal(t, tc.token, token)
		})
	}
}

func TestIsPublic(t *testing.T) {
	assert.True(t, isPublic("/grpc.health.v1.Health/Check"))
	assert.True(t, isPublic("/grpc.reflection.v1.ServerReflection/ServerReflectionInfo"))
	assert.True(t, isPublic("/grpc.reflection.v1alpha.ServerReflection/ServerReflectionInfo"))
	assert.False(t, isPublic("/telescope.v1.IdentityService/WhoAmi"))
	assert.False(t, isPublic("/grpc.health.v1.HealthX/Check"))
}

func TestAuthenticate(t *testing.T) {
	never := func(context.Context, string) (context.Context, error) {
		t.Fatal("a public method must not reach the authenticator")
		return nil, nil
	}
	_, err := authenticate(incoming(), "/grpc.health.v1.Health/Check", never, discard)
	require.NoError(t, err)

	failing := func(ctx context.Context, _ string) (context.Context, error) {
		return ctx, errors.New("lookup failed: db host 10.0.0.5 unreachable")
	}
	_, err = authenticate(incoming("Bearer tlsc_x"), "/telescope.v1.IdentityService/WhoAmi", failing, discard)
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.NotContains(t, err.Error(), "10.0.0.5", "the cause stays in the log")

	_, err = authenticate(incoming(), "/telescope.v1.IdentityService/WhoAmi", failing, discard)
	assert.Equal(t, codes.Unauthenticated, status.Code(err))

	ok := func(ctx context.Context, _ string) (context.Context, error) {
		return common.WithUserInfo(ctx, &common.UserInfo{ID: 7, Username: "alice"}), nil
	}
	c := &call{}
	ctx := context.WithValue(incoming("Bearer tlsc_x"), callKey{}, c)
	authed, err := authenticate(ctx, "/telescope.v1.IdentityService/WhoAmi", ok, discard)
	require.NoError(t, err)
	info, found := common.UserInfoFromContext(authed)
	require.True(t, found)
	assert.Equal(t, "alice", info.Username)
	assert.Equal(t, "alice", c.caller, "the access log learns who called")
}

func TestToStatus(t *testing.T) {
	assert.NoError(t, toStatus(context.Background(), discard, nil))

	err := toStatus(context.Background(), discard, errors.New("pq: relation users does not exist"))
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.NotContains(t, err.Error(), "relation", "an internal error never reaches the client")

	denied := status.Error(codes.PermissionDenied, "insufficient permissions")
	assert.Equal(t, denied, toStatus(context.Background(), discard, denied), "a status passes through")
}

func TestInvalidArgument(t *testing.T) {
	err := invalidArgument(map[string]string{"slug": "slug is taken", "name": "name is required"})
	st := status.Convert(err)
	assert.Equal(t, codes.InvalidArgument, st.Code())
	require.Len(t, st.Details(), 1)
	br, ok := st.Details()[0].(*errdetails.BadRequest)
	require.True(t, ok)
	require.Len(t, br.FieldViolations, 2)
	assert.Equal(t, "name", br.FieldViolations[0].Field, "violations come in field order")
	assert.Equal(t, "slug is taken", br.FieldViolations[1].Description)
}

func TestWithReason(t *testing.T) {
	st := status.Convert(withReason(codes.FailedPrecondition, telescopev1.ErrorReason_CONNECTION_IN_USE, "connection is in use", nil))
	assert.Equal(t, codes.FailedPrecondition, st.Code())
	require.Len(t, st.Details(), 1)
	info, ok := st.Details()[0].(*errdetails.ErrorInfo)
	require.True(t, ok)
	assert.Equal(t, "CONNECTION_IN_USE", info.Reason)
	assert.Equal(t, "telescope", info.Domain)
}

func TestRecoverUnary(t *testing.T) {
	interceptor := recoverUnary(discard)
	_, err := interceptor(context.Background(), nil, &grpc.UnaryServerInfo{FullMethod: "/x/Y"},
		func(context.Context, any) (any, error) { panic("boom: secret detail") })
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.NotContains(t, err.Error(), "secret detail")
}

func captureLog() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, nil)), &buf
}

func TestAuthenticate_LogsWhyACallWasRefused(t *testing.T) {
	const token = "tlsc_0123456789abcdef0123456789abcdef01234567"
	expired := func(ctx context.Context, _ string) (context.Context, error) {
		return ctx, errors.New("auth: invalid api token: expired")
	}
	logger, buf := captureLog()
	_, err := authenticate(incoming("Bearer "+token), "/telescope.v1.IdentityService/WhoAmi", expired, logger)
	assert.Equal(t, codes.Unauthenticated, status.Code(err))
	assert.Contains(t, buf.String(), `"reason":"auth: invalid api token: expired"`)
	assert.Contains(t, buf.String(), `"token_prefix":"`+token[:12]+`"`)
	assert.NotContains(t, buf.String(), token, "the token itself never reaches the log")

	logger, buf = captureLog()
	_, _ = authenticate(incoming("Token "+token), "/telescope.v1.IdentityService/WhoAmi", expired, logger)
	assert.Contains(t, buf.String(), `"reason":"authorization scheme is not Bearer"`)
	assert.NotContains(t, buf.String(), token)
}

func TestInterceptors_APanicIsStillLogged(t *testing.T) {
	logger, buf := captureLog()
	info := &grpc.UnaryServerInfo{FullMethod: "/telescope.v1.IdentityService/WhoAmi"}
	panicking := func(context.Context, any) (any, error) { panic("boom") }
	recovered := func(ctx context.Context, req any) (any, error) {
		return recoverUnary(logger)(ctx, req, info, panicking)
	}
	_, err := logUnary(logger)(context.Background(), nil, info, recovered)
	assert.Equal(t, codes.Internal, status.Code(err))
	assert.Contains(t, buf.String(), `"msg":"grpc request"`, "the access log sits outside recovery")
	assert.Contains(t, buf.String(), `"status":"Internal"`)
}

func TestInterceptors_TheAccessLogCarriesTheRequestID(t *testing.T) {
	var buf bytes.Buffer
	logger := observability.NewLogger(&buf, slog.LevelInfo, false)
	info := &grpc.UnaryServerInfo{FullMethod: "/telescope.v1.IdentityService/WhoAmi"}
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(requestIDKey, "req-grpc-1"))
	var seen string
	logged := func(ctx context.Context, req any) (any, error) {
		return logUnary(logger)(ctx, req, info, func(ctx context.Context, _ any) (any, error) {
			seen = common.RequestIDFrom(ctx)
			return nil, nil
		})
	}
	_, err := metaUnary(nil)(ctx, nil, info, logged)
	require.NoError(t, err)
	assert.Equal(t, "req-grpc-1", seen, "handlers see the request id")
	assert.Contains(t, buf.String(), `"request_id":"req-grpc-1"`)
	assert.Contains(t, buf.String(), `"duration_ms":`)
}

func TestDrain_HealthGoesNotServingBeforeTheServerStops(t *testing.T) {
	srv, err := New(Options{Addr: "127.0.0.1:0", Logger: discard})
	require.NoError(t, err)
	t.Cleanup(func() { srv.Shutdown(context.Background()) })

	resp, err := srv.health.Check(context.Background(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_SERVING, resp.GetStatus())

	srv.Drain()
	resp, err = srv.health.Check(context.Background(), &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	assert.Equal(t, healthpb.HealthCheckResponse_NOT_SERVING, resp.GetStatus())
}

func TestShutdown_ReleasesThePortWithoutServe(t *testing.T) {
	srv, err := New(Options{Addr: "127.0.0.1:0", Logger: discard})
	require.NoError(t, err)
	addr := srv.Addr()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	srv.Shutdown(ctx)

	lis, err := net.Listen("tcp", addr)
	require.NoError(t, err, "a server stopped before it served must not keep its port")
	_ = lis.Close()
}
