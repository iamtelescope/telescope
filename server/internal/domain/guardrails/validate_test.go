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
		MaxStreams:           ptr(10000),
		MaxStreamsPerUser:    ptr(1),
		MaxStreamBytesPerMin: ptr(MaxStreamBytesPerMin),
		MaxStreamTargets:     ptr(50),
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
		FieldMaxStreams:           "Ensure this value is between 1 and 10000.",
		FieldMaxStreamsPerUser:    "Ensure this value is between 1 and 10000.",
		FieldMaxStreamBytesPerMin: "Ensure this value is between 1024 and 1073741824.",
		FieldMaxStreamTargets:     "Ensure this value is between 1 and 10000.",
	}, validate(Limits{
		MaxConcurrent:        ptr(0),
		MaxConcurrentPerUser: ptr(10001),
		Rate:                 &Rate{Requests: 0, Period: time.Minute},
		RatePerUser:          &Rate{Requests: 1, Period: 500 * time.Millisecond},
		Timeout:              301 * time.Second,
		MaxTimeRange:         ptr(time.Second),
		MaxStreams:           ptr(0),
		MaxStreamsPerUser:    ptr(10001),
		MaxStreamBytesPerMin: ptr(1023),
		MaxStreamTargets:     ptr(0),
	}, nil, DefaultMCPLogConfig))

	assert.Equal(t, FieldErrors{FieldTimeout: "This field is required."}, validate(Limits{}, nil, DefaultMCPLogConfig))
	assert.Nil(t, validate(Limits{}, []string{FieldMaxConcurrent}, DefaultMCPLogConfig), "fields outside the mask are not checked")
}

func TestValidateOverride_StreamFields(t *testing.T) {
	assert.Nil(t, validateOverride(OverrideLimits{
		MaxStreamsPerUser: ptr(0), MaxStreamBytesPerMin: ptr(0), MaxStreamTargets: ptr(0),
	}, nil, DefaultMCPLogConfig), "0 is no limit")
	assert.Equal(t, FieldErrors{
		FieldMaxStreamsPerUser:    "Ensure this value is between 1 and 10000.",
		FieldMaxStreamBytesPerMin: "Ensure this value is between 1024 and 1073741824.",
	}, validateOverride(OverrideLimits{
		MaxStreamsPerUser: ptr(-1), MaxStreamBytesPerMin: ptr(100), MaxStreamTargets: ptr(9),
	}, nil, DefaultMCPLogConfig))

	out, fe := applyOverrideMask(OverrideLimits{MaxStreamTargets: ptr(5)}, OverrideLimits{MaxStreamsPerUser: ptr(7)}, []string{FieldMaxStreamsPerUser})
	assert.Nil(t, fe)
	assert.Equal(t, ptr(7), out.MaxStreamsPerUser)
	assert.Equal(t, ptr(5), out.MaxStreamTargets)
}
