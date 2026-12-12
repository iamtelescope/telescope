package guardrails

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestEffective(t *testing.T) {
	cr := Resource{Kind: ResourceConnection, Name: "prod-ch"}
	sr := Resource{Kind: ResourceSource, Name: "nginx"}
	conn := Limits{
		MaxConcurrent:        ptr(20),
		MaxConcurrentPerUser: ptr(5),
		Rate:                 &Rate{Requests: 100, Period: time.Minute},
		Timeout:              time.Minute,
	}
	src := Limits{
		MaxConcurrentPerUser: ptr(10),
		Rate:                 &Rate{Requests: 1000, Period: time.Hour},
		RatePerUser:          &Rate{Requests: 10, Period: time.Minute},
		Timeout:              30 * time.Second,
		MaxTimeRange:         ptr(24 * time.Hour),
	}

	e := effective(conn, src, cr, sr, DefaultMCPLogConfig)
	assert.Equal(t, &EffectiveCount{Value: 20, From: cr}, e.MaxConcurrent, "only the connection sets it")
	assert.Equal(t, &EffectiveCount{Value: 5, From: cr}, e.MaxConcurrentPerUser, "the stricter one wins")
	assert.Equal(t, &EffectiveRate{Value: Rate{Requests: 1000, Period: time.Hour}, From: sr}, e.Rate,
		"1000 an hour is slower than 100 a minute")
	assert.Equal(t, &EffectiveRate{Value: Rate{Requests: 10, Period: time.Minute}, From: sr}, e.RatePerUser)
	assert.Equal(t, EffectiveDuration{Value: 30 * time.Second, From: sr}, e.Timeout)
	assert.Equal(t, &EffectiveDuration{Value: 24 * time.Hour, From: sr}, e.MaxTimeRange)

	same := effective(Limits{Timeout: time.Minute}, Limits{Timeout: time.Minute}, cr, sr, DefaultMCPLogConfig)
	assert.Equal(t, cr, same.Timeout.From, "a tie names the connection, like the quota does")
	assert.Nil(t, same.MaxConcurrent)
}
