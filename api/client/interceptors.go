package client

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

const modulePath = "github.com/iamtelescope/telescope/api"

func Version() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if info.Main.Path == modulePath && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	for _, dep := range info.Deps {
		if dep.Path == modulePath && dep.Version != "" && dep.Version != "(devel)" {
			return dep.Version
		}
	}
	return "dev"
}

func userAgent(extra string) string {
	ua := "telescope-go/" + Version()
	if extra != "" {
		ua = extra + " " + ua
	}
	return ua
}

func logInterceptor(logger *slog.Logger) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)
		level := slog.LevelDebug
		if err != nil {
			level = slog.LevelError
		}
		logger.LogAttrs(ctx, level, "telescope call",
			slog.String("method", method),
			slog.Duration("duration", time.Since(start)),
			slog.String("code", status.Code(err).String()),
		)
		return err
	}
}

type retryPolicy struct {
	maxAttempts    int
	initialBackoff time.Duration
	maxBackoff     time.Duration
	multiplier     float64
}

var defaultRetry = retryPolicy{
	maxAttempts:    4,
	initialBackoff: 100 * time.Millisecond,
	maxBackoff:     2 * time.Second,
	multiplier:     2,
}

const maxRateWait = 30 * time.Second

var readPrefixes = []string{"Get", "List", "Query", "Tail", "Validate", "WhoAmi"}

var mutationPrefixes = []string{"Create", "Update", "Delete", "Grant", "Revoke", "Add", "Remove", "Set", "Regenerate", "Test"}

func hasPrefix(name string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func readOnly(method string) bool {
	return hasPrefix(method[strings.LastIndex(method, "/")+1:], readPrefixes)
}

func retryInterceptor(p retryPolicy) grpc.UnaryClientInterceptor {
	return func(ctx context.Context, method string, req, reply any, cc *grpc.ClientConn, invoker grpc.UnaryInvoker, opts ...grpc.CallOption) error {
		read := readOnly(method)
		backoff := p.initialBackoff
		for attempt := 1; ; attempt++ {
			err := invoker(ctx, method, req, reply, cc, opts...)
			if err == nil || attempt >= p.maxAttempts || (!read && !refusedBeforeStart(err)) {
				return err
			}
			wait, ok := retryWait(ctx, err, backoff)
			if !ok {
				return err
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return err
			case <-timer.C:
			}
			backoff = min(time.Duration(float64(backoff)*p.multiplier), p.maxBackoff)
		}
	}
}

const apiRateSubject = "system/api"

func refusedBeforeStart(err error) bool {
	st, ok := status.FromError(err)
	if !ok || st.Code() != codes.ResourceExhausted {
		return false
	}
	e := fromStatus(st)
	return len(e.Quota) == 1 && e.Quota[0].Subject == apiRateSubject && e.RetryAfter > 0
}

func retryWait(ctx context.Context, err error, backoff time.Duration) (time.Duration, bool) {
	st, ok := status.FromError(err)
	if !ok {
		return 0, false
	}
	jitter := time.Duration(rand.Int64N(int64(backoff)) + 1)
	switch st.Code() {
	case codes.Unavailable:
		if fromStatus(st).Reason == telescopev1.ErrorReason_DATA_SOURCE_ERROR {
			return 0, false
		}
		return jitter, true
	case codes.ResourceExhausted:
		e := fromStatus(st)
		switch {
		case len(e.Quota) == 0:
			return 0, false
		case e.RetryAfter == 0:
			return jitter, true
		case e.RetryAfter > maxRateWait:
			return 0, false
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < e.RetryAfter {
			return 0, false
		}
		return e.RetryAfter, true
	default:
		return 0, false
	}
}
