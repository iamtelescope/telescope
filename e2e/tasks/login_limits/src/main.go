package main

import (
	"context"
	"fmt"
	"net/http"

	"github.com/iamtelescope/axon/sdk"

	"github.com/iamtelescope/telescope-e2e/internal/tele"
	loginlimitspb "github.com/iamtelescope/telescope-e2e/tasks/login_limits"
)

type loginLimits struct{}

const (
	defaultMaxAttempts     = 15
	defaultExpectAllowance = 10

	wrongPassword = "definitely-not-the-password"
)

func (loginLimits) Execute(ctx context.Context, in *loginlimitspb.Input) (*loginlimitspb.Output, error) {
	if in.GetTelescope().GetHost() == "" {
		return nil, fmt.Errorf("telescope dependency missing")
	}
	base := fmt.Sprintf("http://%s:%d", in.GetTelescope().GetHost(), in.GetTelescope().GetPort())

	victim := in.GetUser().GetUsername()
	victimPassword := in.GetUser().GetPassword()
	if victim == "" || victimPassword == "" {
		return nil, fmt.Errorf("user dependency missing")
	}

	maxAttempts := int(in.GetMaxAttempts())
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxAttempts
	}
	allowance := int(in.GetExpectAllowance())
	if allowance <= 0 {
		allowance = defaultExpectAllowance
	}
	if maxAttempts <= allowance {
		return nil, fmt.Errorf("max_attempts (%d) must exceed expect_allowance (%d), "+
			"or the throttle can never be observed", maxAttempts, allowance)
	}

	log := sdk.Logger()
	probe, err := tele.NewLoginProbe(ctx, base)
	if err != nil {
		return nil, err
	}

	// Burn part of the allowance, then spend a good password. If the success
	// clears the counter, the sweep below gets the full allowance again; if it
	// does not, 429 arrives early and the assertion there catches it.
	log.Info("spending part of the allowance before a success", "username", victim, "failures", 3)
	for i := 1; i <= 3; i++ {
		res, err := probe.Attempt(ctx, victim, wrongPassword)
		if err != nil {
			return nil, err
		}
		if res.Status != http.StatusUnauthorized {
			return nil, fmt.Errorf("warmup attempt %d: expected 401, got %d: %.200s",
				i, res.Status, res.Body)
		}
	}
	res, err := probe.Attempt(ctx, victim, victimPassword)
	if err != nil {
		return nil, err
	}
	if res.Status != http.StatusSeeOther {
		return nil, fmt.Errorf("correct password after %d failures: expected 303, got %d: %.200s",
			3, res.Status, res.Body)
	}
	log.Info("correct password accepted, counter should now be clear", "username", victim)

	blockedAt := 0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		res, err := probe.Attempt(ctx, victim, wrongPassword)
		if err != nil {
			return nil, err
		}
		switch res.Status {
		case http.StatusUnauthorized:
			continue
		case http.StatusTooManyRequests:
			if res.RetryAfter == "" {
				return nil, fmt.Errorf("attempt %d was throttled without a Retry-After header", attempt)
			}
			blockedAt = attempt
			log.Info("throttled", "attempt", attempt, "retry_after", res.RetryAfter)
		default:
			return nil, fmt.Errorf("attempt %d: expected 401 or 429, got %d: %.200s",
				attempt, res.Status, res.Body)
		}
		break
	}
	if blockedAt == 0 {
		return nil, fmt.Errorf("%d consecutive bad passwords for %q were all accepted for processing; "+
			"the login throttle is not in effect", maxAttempts, victim)
	}
	if blockedAt != allowance+1 {
		return nil, fmt.Errorf("throttle fired on attempt %d, expected %d (allowance %d, "+
			"then one refusal). Earlier: either the success above did not reset the per-user "+
			"counter, or the per-address allowance this workflow shares was already spent by "+
			"the tasks before this one. Later: the per-user allowance is wider than "+
			"expect_allowance says",
			blockedAt, allowance+1, allowance)
	}

	// Still blocked, not merely slowed: the very next attempt with the RIGHT
	// password must also be refused, or the limiter is checking the password
	// first and the expensive work is not actually being skipped.
	res, err = probe.Attempt(ctx, victim, victimPassword)
	if err != nil {
		return nil, err
	}
	if res.Status != http.StatusTooManyRequests {
		return nil, fmt.Errorf("a throttled account was let in with the correct password "+
			"(got %d); the limit must apply before the credential check", res.Status)
	}

	// The whole point of a throttle over a lockout: someone else is unaffected.
	adminUser := in.GetAdminUsername()
	if adminUser == "" {
		adminUser = "telescope"
	}
	adminPassword := in.GetAdminPassword()
	if adminPassword == "" {
		adminPassword = "telescope"
	}
	log.Info("checking another account still signs in while the first is throttled",
		"username", adminUser)
	if _, err := tele.Login(ctx, base, adminUser, adminPassword); err != nil {
		return nil, fmt.Errorf("throttling %q denied %q as well, which makes this a lockout "+
			"rather than a throttle: %w", victim, adminUser, err)
	}

	return &loginlimitspb.Output{
		BlockedAtAttempt:     int32(blockedAt),
		AdminLoginUnaffected: true,
	}, nil
}

func main() {
	sdk.RunProto[*loginlimitspb.Input, *loginlimitspb.Output](loginLimits{})
}
