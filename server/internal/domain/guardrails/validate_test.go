package guardrails

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func ptr[T any](v T) *T { return &v }

func TestApplyMask(t *testing.T) {
	current := Limits{MaxConcurrentPerUser: ptr(10), Timeout: time.Minute}
	in := Limits{MaxConcurrent: ptr(20), Timeout: 30 * time.Second}

	out, fe := applyMask(current, in, []string{FieldMaxConcurrent})
	assert.Nil(t, fe)
	assert.Equal(t, ptr(20), out.MaxConcurrent)
	assert.Equal(t, ptr(10), out.MaxConcurrentPerUser, "a field outside the mask is kept")
	assert.Equal(t, time.Minute, out.Timeout)

	out, fe = applyMask(current, in, nil)
	assert.Nil(t, fe)
	assert.Nil(t, out.MaxConcurrentPerUser, "an empty mask replaces every field")
	assert.Equal(t, 30*time.Second, out.Timeout)

	_, fe = applyMask(current, in, []string{"bogus"})
	assert.Contains(t, fe, "update_mask")
}

func TestValidate(t *testing.T) {
	ok := Limits{
		MaxConcurrent:        ptr(20),
		MaxConcurrentPerUser: ptr(5),
		Rate:                 &Rate{Requests: 60, Period: time.Minute},
		RatePerUser:          &Rate{Requests: 1, Period: time.Hour},
		Timeout:              300 * time.Second,
		MaxTimeRange:         ptr(24 * time.Hour),
	}
	assert.Nil(t, validate(ok, nil, DefaultMCPLogConfig))
	assert.Nil(t, validate(Limits{Timeout: time.Second}, nil, DefaultMCPLogConfig), "everything but the timeout may be unset")

	assert.Equal(t, FieldErrors{
		FieldMaxConcurrent:        "Ensure this value is between 1 and 10000.",
		FieldMaxConcurrentPerUser: "Ensure this value is between 1 and 10000.",
		"rate.requests":           "Ensure this value is between 1 and 1000000.",
		"rate_per_user.period":    "Ensure this value is between 1s and 24h0m0s.",
		FieldTimeout:              "Ensure this value is between 1s and 5m0s.",
		FieldMaxTimeRange:         "Ensure this value is between 1m0s and 8760h0m0s.",
	}, validate(Limits{
		MaxConcurrent:        ptr(0),
		MaxConcurrentPerUser: ptr(10001),
		Rate:                 &Rate{Requests: 0, Period: time.Minute},
		RatePerUser:          &Rate{Requests: 1, Period: 500 * time.Millisecond},
		Timeout:              301 * time.Second,
		MaxTimeRange:         ptr(time.Second),
	}, nil, DefaultMCPLogConfig))

	assert.Equal(t, FieldErrors{FieldTimeout: "This field is required."}, validate(Limits{}, nil, DefaultMCPLogConfig))
	assert.Nil(t, validate(Limits{}, []string{FieldMaxConcurrent}, DefaultMCPLogConfig), "fields outside the mask are not checked")
}
