package sources

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

type fakeLimiter struct {
	grant guardrails.Grant
	err   error
}

func (f fakeLimiter) Acquire(context.Context, model.Principal, guardrails.SourceRef, guardrails.Operation, time.Duration) (guardrails.Grant, error) {
	return f.grant, f.err
}

func queries(t *testing.T, slug, outcome string) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, sourceQueries.WithLabelValues(slug, "clickhouse", "logs", outcome).Write(&m))
	return m.GetCounter().GetValue()
}

func timed(t *testing.T, slug string) uint64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, sourceQueryDuration.WithLabelValues(slug, "clickhouse", "logs").(prometheus.Metric).Write(&m))
	return m.GetHistogram().GetSampleCount()
}

func target(slug string) fetchTarget {
	return fetchTarget{src: datasources.SourceContext{Slug: slug, Kind: "clickhouse"}}
}

func TestMetrics_ARunCountsItsOutcome(t *testing.T) {
	ctx := context.Background()
	svc := &service{limiter: fakeLimiter{}}
	for _, tc := range []struct {
		outcome string
		finish  func(*fetchRun)
	}{
		{outcomeOK, func(*fetchRun) {}},
		{outcomePartial, func(r *fetchRun) { r.stopped(time.Now()) }},
		{outcomeInvalid, func(r *fetchRun) { r.invalid() }},
		{outcomeError, func(r *fetchRun) { _ = r.fail(errors.New("boom")) }},
	} {
		slug := "metrics-run-" + tc.outcome
		run, fe, err := svc.start(ctx, model.Principal{}, target(slug), datasources.OperationLogs, 0)
		require.NoError(t, err)
		require.Nil(t, fe)
		tc.finish(run)
		run.end()
		assert.Equal(t, 1.0, queries(t, slug, tc.outcome), tc.outcome)
		assert.EqualValues(t, 1, timed(t, slug), tc.outcome)
	}
}

func TestMetrics_ACanceledCallerIsNotAnError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	svc := &service{limiter: fakeLimiter{}}
	run, _, err := svc.start(ctx, model.Principal{}, target("metrics-canceled"), datasources.OperationLogs, 0)
	require.NoError(t, err)
	cancel()
	_ = run.fail(context.Canceled)
	run.end()
	assert.Equal(t, 1.0, queries(t, "metrics-canceled", outcomeCanceled))
}

func TestMetrics_ATimeoutIsItsOwnOutcome(t *testing.T) {
	svc := &service{limiter: fakeLimiter{grant: guardrails.Grant{Timeout: time.Nanosecond}}}
	run, _, err := svc.start(context.Background(), model.Principal{}, target("metrics-timeout"), datasources.OperationLogs, 0)
	require.NoError(t, err)
	<-run.ctx.Done()
	_ = run.fail(context.DeadlineExceeded)
	run.end()
	assert.Equal(t, 1.0, queries(t, "metrics-timeout", outcomeTimeout))
}

func TestMetrics_ARefusedReadIsCountedButNotTimed(t *testing.T) {
	for _, tc := range []struct {
		slug string
		err  error
		want string
	}{
		{"metrics-quota", &guardrails.QuotaError{Counter: guardrails.CounterConcurrentPerUser}, outcomeRefused},
		{"metrics-window", &guardrails.WindowError{Max: time.Hour}, outcomeRefused},
		{"metrics-limiter-down", errors.New("store down"), outcomeError},
	} {
		svc := &service{limiter: fakeLimiter{err: tc.err}}
		run, _, _ := svc.start(context.Background(), model.Principal{}, target(tc.slug), datasources.OperationLogs, 0)
		assert.Nil(t, run, tc.slug)
		assert.Equal(t, 1.0, queries(t, tc.slug, tc.want), tc.slug)
		assert.Zero(t, timed(t, tc.slug), tc.slug)
	}
}

func TestMetrics_ARunCountsTheSQLQueriesItSent(t *testing.T) {
	svc := &service{limiter: fakeLimiter{grant: guardrails.Grant{Timeout: time.Minute}}}
	observed := func(slug string) *dto.Histogram {
		var m dto.Metric
		require.NoError(t, sourceSQLQueries.WithLabelValues(slug, "clickhouse", "logs").(prometheus.Metric).Write(&m))
		return m.GetHistogram()
	}
	for slug, sent := range map[string]int{"metrics-sql-none": 0, "metrics-sql-three": 3} {
		run, _, err := svc.start(context.Background(), model.Principal{}, target(slug), datasources.OperationLogs, 0)
		require.NoError(t, err)
		for range sent {
			datasources.QuerySent(run.ctx)
		}
		run.end()
		assert.EqualValues(t, min(sent, 1), observed(slug).GetSampleCount(), slug)
		assert.EqualValues(t, sent, observed(slug).GetSampleSum(), slug)
	}
}
