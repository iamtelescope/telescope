package guardrails

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestErrorTexts(t *testing.T) {
	src := Resource{Kind: ResourceSource, Name: "nginx"}
	conn := Resource{Kind: ResourceConnection, Name: "prod-ch"}

	assert.Equal(t, "Limit reached on source nginx: 3 concurrent queries per user. Try again later.",
		(&QuotaError{Resource: src, Counter: CounterConcurrentPerUser, Limit: 3}).Error())
	assert.Equal(t, "Limit reached on connection prod-ch: 20 concurrent queries. Try again later.",
		(&QuotaError{Resource: conn, Counter: CounterConcurrent, Limit: 20}).Error())
	assert.Equal(t, "Limit reached on source nginx: 60 queries per 1m per user. Retry in 23s.",
		(&QuotaError{Resource: src, Counter: CounterRatePerUser, Limit: 60, Period: time.Minute, RetryAfter: 22600 * time.Millisecond}).Error())
	assert.Equal(t, "Limit reached on source nginx: 3 open streams per user. Try again later.",
		(&QuotaError{Resource: src, Counter: CounterStreamsPerUser, Limit: 3}).Error())
	assert.Equal(t, "Limit reached on connection prod-ch: 40 open streams. Try again later.",
		(&QuotaError{Resource: conn, Counter: CounterStreams, Limit: 40}).Error())
	assert.Equal(t, "rate = 100 per 1h", (&QuotaError{Counter: CounterRate, Limit: 100, Period: time.Hour}).Description())

	assert.Equal(t, "The time range is longer than the 24h allowed on source nginx.",
		(&WindowError{Resource: src, Max: 24 * time.Hour}).Error())
	assert.Equal(t, "The query ran out of time: the timeout is 1m30s on connection prod-ch.",
		(&TimeoutError{Resource: conn, Timeout: 90 * time.Second}).Error())
}

func TestFormatDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		30 * time.Second:       "30s",
		time.Minute:            "1m",
		90 * time.Minute:       "1h30m",
		24 * time.Hour:         "24h",
		300 * time.Millisecond: "300ms",
	} {
		assert.Equal(t, want, formatDuration(d))
	}
}

func TestGrantTimeoutErr(t *testing.T) {
	g := Grant{Timeout: 10 * time.Millisecond, TimeoutFrom: Resource{Kind: ResourceSource, Name: "nginx"}}

	parent := context.Background()
	ctx, cancel := g.WithTimeout(parent)
	defer cancel()
	<-ctx.Done()
	err := g.TimeoutErr(parent, ctx, nil)
	var te *TimeoutError
	assert.True(t, errors.As(err, &te), "our own deadline fired")
	assert.True(t, errors.Is(err, context.DeadlineExceeded))

	early, cancelEarly := context.WithTimeout(parent, time.Millisecond)
	defer cancelEarly()
	ctx2, cancel2 := g.WithTimeout(early)
	defer cancel2()
	<-ctx2.Done()
	assert.Nil(t, g.TimeoutErr(early, ctx2, nil), "the caller's own deadline is not our limit")

	slow := Grant{Timeout: time.Minute, TimeoutFrom: g.TimeoutFrom}
	live, cancelLive := slow.WithTimeout(parent)
	defer cancelLive()
	sourceSaid := datasources.SourceTimedOut(errors.New("Code: 159. DB::Override: Timeout exceeded (TIMEOUT_EXCEEDED)"))
	err = slow.TimeoutErr(parent, live, sourceSaid)
	assert.True(t, errors.As(err, &te), "the source stopping the query at our timeout is our timeout, even a moment before ctx fires")
	assert.Nil(t, slow.TimeoutErr(parent, live, errors.New("Code: 241. Memory limit exceeded")), "any other failure stays the source's")
}
