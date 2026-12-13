package grpcapi

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/observability"
)

const authorizationKey = "authorization"

const bearerScheme = "bearer "

var publicServices = map[string]struct{}{
	"grpc.health.v1.Health":                    {},
	"grpc.reflection.v1.ServerReflection":      {},
	"grpc.reflection.v1alpha.ServerReflection": {},
}

func serviceOf(fullMethod string) string {
	trimmed := strings.TrimPrefix(fullMethod, "/")
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		return trimmed[:i]
	}
	return trimmed
}

func isPublic(fullMethod string) bool {
	_, ok := publicServices[serviceOf(fullMethod)]
	return ok
}

var errUnauthenticated = status.Error(codes.Unauthenticated, "authentication required")

func bearerTokenReason(ctx context.Context) (string, string) {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return "", "no authorization header"
	}
	values := md.Get(authorizationKey)
	switch {
	case len(values) == 0:
		return "", "no authorization header"
	case len(values) > 1:
		return "", "more than one authorization header"
	}
	raw := values[0]
	if len(raw) < len(bearerScheme) || !strings.EqualFold(raw[:len(bearerScheme)], bearerScheme) {
		return "", "authorization scheme is not Bearer"
	}
	token := strings.TrimSpace(raw[len(bearerScheme):])
	if token == "" {
		return "", "empty bearer token"
	}
	return token, ""
}

func refuse(ctx context.Context, logger *slog.Logger, fullMethod, reason string, attrs ...slog.Attr) error {
	attrs = append([]slog.Attr{slog.String("method", fullMethod), slog.String("reason", reason)}, attrs...)
	logger.LogAttrs(ctx, slog.LevelInfo, "grpc authentication refused", attrs...)
	return errUnauthenticated
}

func authenticate(ctx context.Context, fullMethod string, auth Authenticate, logger *slog.Logger) (context.Context, error) {
	ctx = common.WithUserInfo(ctx, nil)
	if isPublic(fullMethod) {
		return ctx, nil
	}
	token, reason := bearerTokenReason(ctx)
	if reason != "" {
		return ctx, refuse(ctx, logger, fullMethod, reason)
	}
	if auth == nil {
		return ctx, refuse(ctx, logger, fullMethod, "no authenticator configured")
	}
	authed, err := auth(ctx, token)
	if err != nil {
		var attrs []slog.Attr
		if common.IsAPITokenFormat(token) {
			attrs = append(attrs, slog.String("token_prefix", common.APITokenDisplayPrefix(token)))
		}
		return ctx, refuse(ctx, logger, fullMethod, err.Error(), attrs...)
	}
	if info, ok := common.UserInfoFromContext(authed); ok {
		if call := callFrom(authed); call != nil {
			call.caller = info.Username
		}
	}
	return authed, nil
}

func authUnary(auth Authenticate, logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		authed, err := authenticate(ctx, info.FullMethod, auth, logger)
		if err != nil {
			return nil, err
		}
		return handler(authed, req)
	}
}

type wrappedStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (w *wrappedStream) Context() context.Context { return w.ctx }

func authStream(auth Authenticate, logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		authed, err := authenticate(ss.Context(), info.FullMethod, auth, logger)
		if err != nil {
			return err
		}
		return handler(srv, &wrappedStream{ServerStream: ss, ctx: authed})
	}
}

type callKey struct{}

type call struct {
	caller string
}

func callFrom(ctx context.Context) *call {
	c, _ := ctx.Value(callKey{}).(*call)
	return c
}

func logCall(ctx context.Context, logger *slog.Logger, method string, start time.Time, c *call, err error) {
	logger.LogAttrs(ctx, slog.LevelInfo, "grpc request",
		slog.String("method", method),
		slog.String("status", status.Code(err).String()),
		observability.DurationMS(time.Since(start)),
		slog.String("caller", c.caller),
	)
}

func logUnary(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		c := &call{}
		resp, err := handler(context.WithValue(ctx, callKey{}, c), req)
		logCall(ctx, logger, info.FullMethod, start, c, err)
		return resp, err
	}
}

func logStream(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		c := &call{}
		err := handler(srv, &wrappedStream{ServerStream: ss, ctx: context.WithValue(ss.Context(), callKey{}, c)})
		logCall(ss.Context(), logger, info.FullMethod, start, c, err)
		return err
	}
}

var errInternal = status.Error(codes.Internal, "internal error")

func logPanic(ctx context.Context, logger *slog.Logger, method string, recovered any) {
	logger.LogAttrs(ctx, slog.LevelError, "grpc handler panicked",
		slog.String("method", method),
		slog.Any("panic", recovered),
		slog.String("stack", string(debug.Stack())),
	)
}

func recoverUnary(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				logPanic(ctx, logger, info.FullMethod, r)
				resp, err = nil, errInternal
			}
		}()
		return handler(ctx, req)
	}
}

func recoverStream(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if r := recover(); r != nil {
				logPanic(ss.Context(), logger, info.FullMethod, r)
				err = errInternal
			}
		}()
		return handler(srv, ss)
	}
}
