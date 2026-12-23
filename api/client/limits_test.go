package client_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/protoadapt"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func limitReached(retry time.Duration) error {
	details := []protoadapt.MessageV1{&errdetails.QuotaFailure{Violations: []*errdetails.QuotaFailure_Violation{{
		Subject: "source/nginx", Description: "max_concurrent_per_user = 3",
	}}}}
	if retry > 0 {
		details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(retry)})
	}
	st, _ := status.New(codes.ResourceExhausted, "Limit reached on source nginx").WithDetails(details...)
	return st.Err()
}

func TestQuotaErrors(t *testing.T) {
	ctx := context.Background()
	h := newHarness(t)
	h.identity.failures = []error{limitReached(time.Minute)}
	_, err := h.client(t).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	if !errors.Is(err, client.ErrQuotaExceeded) || !errors.Is(err, client.ErrResourceExhausted) {
		t.Fatalf("err = %v", err)
	}
	var e *client.Error
	if !errors.As(err, &e) {
		t.Fatalf("not a client.Error: %v", err)
	}
	if e.RetryAfter != time.Minute {
		t.Errorf("RetryAfter = %s", e.RetryAfter)
	}
	if len(e.Quota) != 1 || e.Quota[0].Subject != "source/nginx" || e.Quota[0].Description != "max_concurrent_per_user = 3" {
		t.Errorf("Quota = %+v", e.Quota)
	}

	h = newHarness(t)
	h.identity.failures = []error{status.Error(codes.ResourceExhausted, "message larger than max")}
	_, err = h.client(t).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	if errors.Is(err, client.ErrQuotaExceeded) || !errors.Is(err, client.ErrResourceExhausted) {
		t.Errorf("a bare RESOURCE_EXHAUSTED is not a limit: %v", err)
	}
}

func TestRetryPolicyOnLimits(t *testing.T) {
	ctx := context.Background()

	h := newHarness(t)
	h.identity.failures = []error{limitReached(0)}
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); err != nil {
		t.Fatalf("a concurrency limit is retried: %v", err)
	}
	if h.identity.calls != 2 {
		t.Errorf("%d calls, want 2", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{limitReached(50 * time.Millisecond)}
	started := time.Now()
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); err != nil {
		t.Fatalf("a short rate wait is retried: %v", err)
	}
	if took := time.Since(started); took < 50*time.Millisecond {
		t.Errorf("retried after %s, before RetryInfo said", took)
	}

	h = newHarness(t)
	h.identity.failures = []error{limitReached(time.Minute)}
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{}); !errors.Is(err, client.ErrQuotaExceeded) {
		t.Errorf("err = %v", err)
	}
	if h.identity.calls != 1 {
		t.Errorf("a wait over 30s is not done inside the call: %d calls", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{limitReached(2 * time.Second)}
	short, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if _, err := h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(short, &telescopev1.WhoAmiRequest{}); !errors.Is(err, client.ErrQuotaExceeded) {
		t.Errorf("err = %v", err)
	}
	if h.identity.calls != 1 {
		t.Errorf("a wait past the deadline is not done: %d calls", h.identity.calls)
	}

	h = newHarness(t)
	h.identity.failures = []error{status.Error(codes.ResourceExhausted, "message larger than max")}
	_, _ = h.client(t, client.WithRetryPolicy()).Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
	if h.identity.calls != 1 {
		t.Errorf("a bare RESOURCE_EXHAUSTED is not retried: %d calls", h.identity.calls)
	}
}

func apiRateReached(retry time.Duration) error {
	details := []protoadapt.MessageV1{&errdetails.QuotaFailure{Violations: []*errdetails.QuotaFailure_Violation{{
		Subject: "system/api", Description: "api_rate_per_user = 600 per 1m",
	}}}}
	if retry > 0 {
		details = append(details, &errdetails.RetryInfo{RetryDelay: durationpb.New(retry)})
	}
	st, _ := status.New(codes.ResourceExhausted, "API rate limit reached").WithDetails(details...)
	return st.Err()
}

func TestRetryPolicyOnAMutationOverTheAPIRate(t *testing.T) {
	for _, c := range []struct {
		name    string
		failure error
		calls   int
	}{
		{"the API rate refuses a call before it starts", apiRateReached(20 * time.Millisecond), 2},
		{"a long wait is for the caller to decide", apiRateReached(time.Minute), 1},
		{"no time to wait", apiRateReached(0), 1},
		{"a guardrail of a source", limitReached(20 * time.Millisecond), 1},
		{"a bare RESOURCE_EXHAUSTED", status.Error(codes.ResourceExhausted, "message larger than max"), 1},
		{"a lost reply", status.Error(codes.Unavailable, "connection reset"), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			h.sources.failures = []error{c.failure}
			_, err := h.client(t, client.WithRetryPolicy()).Sources.Create(context.Background(), &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{Name: "x"}})
			if h.sources.creates != c.calls {
				t.Errorf("%d calls, want %d: %v", h.sources.creates, c.calls, err)
			}
			if retried := errors.Is(err, client.ErrInvalidArgument); retried != (c.calls == 2) {
				t.Errorf("err = %v", err)
			}
		})
	}
}
