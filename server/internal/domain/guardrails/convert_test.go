package guardrails

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/store"
)

func TestRateUsed(t *testing.T) {
	now := time.Unix(1000, 0)
	r := Rate{Requests: 60, Period: time.Minute}

	used, reset := rateUsed(nil, now, r)
	assert.Equal(t, 0, used)
	assert.Equal(t, time.Duration(0), reset)

	past := now.Add(-time.Second)
	used, _ = rateUsed(&past, now, r)
	assert.Equal(t, 0, used, "a TAT in the past is an empty bucket")

	tat := now.Add(40 * time.Second)
	used, reset = rateUsed(&tat, now, r)
	assert.Equal(t, 40, used)
	assert.Equal(t, 40*time.Second, reset)

	part := now.Add(1500 * time.Millisecond)
	used, _ = rateUsed(&part, now, r)
	assert.Equal(t, 2, used, "a partly drained request still counts")

	full := now.Add(time.Hour)
	used, _ = rateUsed(&full, now, r)
	assert.Equal(t, 60, used, "never more than the limit")
}

func TestQuotaFromStore(t *testing.T) {
	now := time.Unix(1000, 0)
	tat := now.Add(30 * time.Second)
	row := store.GuardrailQuotaRow{
		Now: now,
		Connection: store.Guardrails{
			MaxConcurrent:        ptr(20),
			MaxConcurrentPerUser: ptr(5),
			TimeoutMS:            60000,
			MaxTimeRangeMS:       ptr(int64(7 * 24 * time.Hour / time.Millisecond)),
			MaxStreams:           ptr(40),
			MaxStreamBytesPerMin: ptr(4096),
			MaxStreamTargets:     ptr(100),
		},
		Source: store.Guardrails{
			MaxConcurrentPerUser: ptr(10),
			RatePerUserRequests:  ptr(60),
			RatePerUserPeriodMS:  ptr(int64(60000)),
			TimeoutMS:            30000,
			MaxTimeRangeMS:       ptr(int64(24 * time.Hour / time.Millisecond)),
			MaxStreamsPerUser:    ptr(3),
			MaxStreamBytesPerMin: ptr(1 << 20),
			MaxStreamTargets:     ptr(50),
		},
		Counts:  store.GuardrailCounts{ConnectionAll: 18, ConnectionUser: 2, SourceAll: 4, SourceUser: 2},
		Streams: store.GuardrailCounts{ConnectionAll: 7, ConnectionUser: 1, SourceAll: 5, SourceUser: 1},
		Tats:    store.GuardrailRateTats{SourceUser: &tat},
	}
	ref := SourceRef{ID: 2, Slug: "nginx", ConnectionID: 1, ConnectionSlug: "prod-ch"}
	conn := Resource{Kind: ResourceConnection, Name: "prod-ch"}
	src := Resource{Kind: ResourceSource, Name: "nginx"}

	q := quotaFromStore(row, ref, DefaultMCPLogConfig)
	assert.Equal(t, 30*time.Second, q.Timeout)
	assert.Equal(t, src, q.TimeoutFrom, "the stricter timeout wins")
	assert.Equal(t, 24*time.Hour, *q.MaxTimeRange)
	assert.Equal(t, src, *q.MaxTimeRangeFrom)
	assert.Equal(t, []QuotaCounter{
		{Resource: conn, Counter: CounterConcurrent, Used: 18, Limit: 20},
		{Resource: conn, Counter: CounterConcurrentPerUser, Used: 2, Limit: 5},
		{Resource: src, Counter: CounterConcurrentPerUser, Used: 2, Limit: 10},
		{Resource: src, Counter: CounterRatePerUser, Used: 30, Limit: 60, Period: time.Minute, ResetIn: 30 * time.Second},
		{Resource: conn, Counter: CounterStreams, Used: 7, Limit: 40},
		{Resource: src, Counter: CounterStreamsPerUser, Used: 1, Limit: 3},
	}, q.Counters, "only the limits that are set, connection first, streams counted apart")
	assert.Equal(t, &EffectiveCount{Value: 4096, From: conn}, q.StreamBytes)
	assert.Equal(t, &EffectiveCount{Value: 50, From: src}, q.StreamTargets)
}
