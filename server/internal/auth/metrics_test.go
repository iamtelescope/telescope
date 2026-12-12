package auth

import (
	"errors"
	"testing"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

func loginCount(t *testing.T, provider, outcome string) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, logins.WithLabelValues(provider, outcome).Write(&m))
	return m.GetCounter().GetValue()
}

func TestLoginMetrics_LocalFailuresBySortOfRefusal(t *testing.T) {
	for reason, outcome := range map[string]string{
		reasonBadPassword:        loginFailed,
		reasonUnknownUser:        loginFailed,
		reasonInactiveUser:       loginFailed,
		reasonMalformedInput:     loginFailed,
		reasonRateLimited:        loginThrottled,
		reasonLookupFailed:       loginError,
		reasonLimiterUnavailable: loginError,
	} {
		before := loginCount(t, store.ProviderLocal, outcome)
		countLocalFailure(reason)
		assert.Equal(t, before+1, loginCount(t, store.ProviderLocal, outcome), reason)
	}
}

func TestLoginMetrics_ProviderSignIn(t *testing.T) {
	const provider = "metrics-test-provider"
	countProviderSignIn(provider, nil)
	countProviderSignIn(provider, ErrUserInactive)
	countProviderSignIn(provider, errors.New("db down"))
	assert.Equal(t, 1.0, loginCount(t, provider, loginOK))
	assert.Equal(t, 1.0, loginCount(t, provider, loginFailed))
	assert.Equal(t, 1.0, loginCount(t, provider, loginError))
}
