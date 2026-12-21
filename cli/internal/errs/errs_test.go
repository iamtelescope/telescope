package errs

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"github.com/iamtelescope/telescope/api/client"
	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func TestEveryErrorReasonHasAHint(t *testing.T) {
	values := telescopev1.ErrorReason(0).Descriptor().Values()
	for i := range values.Len() {
		v := values.Get(i)
		if v.Number() == 0 {
			continue
		}
		if ReasonHints[telescopev1.ErrorReason(v.Number())] == "" {
			t.Errorf("ErrorReason %s has no hint in ReasonHints", v.Name())
		}
	}
}

func TestFromClientError(t *testing.T) {
	cases := []struct {
		in        *client.Error
		code      string
		exit      int
		retryable bool
	}{
		{&client.Error{Code: codes.NotFound, Message: "source not found"}, "not_found", ExitError, false},
		{&client.Error{Code: codes.Unauthenticated, Message: "authentication required"}, "unauthenticated", ExitLogin, false},
		{&client.Error{Code: codes.Unavailable, Message: "down"}, "unavailable", ExitError, true},
		{&client.Error{Code: codes.Unavailable, Reason: telescopev1.ErrorReason_DATA_SOURCE_ERROR, Message: "memory"}, "data_source_error", ExitError, false},
		{&client.Error{Code: codes.Aborted, Reason: telescopev1.ErrorReason_ETAG_MISMATCH}, "etag_mismatch", ExitError, false},
		{&client.Error{Code: codes.ResourceExhausted, Quota: []client.QuotaViolation{{Subject: "s", Description: "d"}}, RetryAfter: 2 * time.Second}, "resource_exhausted", ExitError, true},
		{&client.Error{Code: codes.DeadlineExceeded}, "deadline_exceeded", ExitError, false},
	}
	for _, c := range cases {
		e := From(fmt.Errorf("wrapped: %w", c.in))
		if e.Body.Code != c.code || e.Exit != c.exit || e.Body.Retryable != c.retryable {
			t.Errorf("%v: got code=%s exit=%d retryable=%v", c.in, e.Body.Code, e.Exit, e.Body.Retryable)
		}
		if e.Body.Hint == "" {
			t.Errorf("%v: no hint", c.in)
		}
		if e.Body.Message == "" {
			t.Errorf("%v: no message", c.in)
		}
	}
	e := From(&client.Error{Code: codes.ResourceExhausted, Quota: []client.QuotaViolation{{Subject: "s", Description: "d"}}, RetryAfter: 2 * time.Second})
	if e.Body.RetryAfter != "2s" || e.Body.Quota == nil {
		t.Errorf("quota details: %#v", e.Body)
	}
	e = From(&client.Error{Code: codes.InvalidArgument, Fields: map[string]string{"start": "bad"}})
	if e.Body.Fields["start"] != "bad" {
		t.Errorf("fields: %#v", e.Body)
	}
}

func TestFromOtherErrors(t *testing.T) {
	if e := From(context.Canceled); e.Body.Code != CodeCanceled {
		t.Errorf("canceled: %#v", e.Body)
	}
	if e := From(fmt.Errorf("boom")); e.Body.Code != CodeInternal || e.Exit != ExitError {
		t.Errorf("other: %#v", e)
	}
	u := Usage("bad flag")
	if From(fmt.Errorf("x: %w", u)) != u || u.Exit != ExitUsage {
		t.Error("a CLI error passes through")
	}
}

func TestCodeOf(t *testing.T) {
	for c, want := range map[codes.Code]string{
		codes.NotFound: "not_found", codes.PermissionDenied: "permission_denied", codes.Unauthenticated: "unauthenticated",
		codes.FailedPrecondition: "failed_precondition", codes.Canceled: "canceled",
	} {
		if got := CodeOf(c); got != want {
			t.Errorf("%s: %s", c, got)
		}
	}
}
