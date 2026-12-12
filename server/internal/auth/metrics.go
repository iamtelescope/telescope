package auth

import (
	"errors"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	loginOK        = "ok"
	loginFailed    = "failed"
	loginThrottled = "throttled"
	loginError     = "error"
)

var logins = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_logins_total",
	Help: "Sign-ins, by provider and outcome: ok, failed (the credential or the account was refused), throttled (too many attempts) or error (the server could not decide).",
}, "provider", "outcome")

func countLocalSuccess() {
	logins.WithLabelValues(store.ProviderLocal, loginOK).Inc()
}

func countLocalFailure(reason string) {
	outcome := loginFailed
	switch reason {
	case reasonRateLimited:
		outcome = loginThrottled
	case reasonLookupFailed, reasonLimiterUnavailable:
		outcome = loginError
	}
	logins.WithLabelValues(store.ProviderLocal, outcome).Inc()
}

func countProviderSignIn(provider string, err error) {
	switch {
	case err == nil:
		logins.WithLabelValues(provider, loginOK).Inc()
	case errors.Is(err, ErrUserInactive):
		logins.WithLabelValues(provider, loginFailed).Inc()
	default:
		logins.WithLabelValues(provider, loginError).Inc()
	}
}
