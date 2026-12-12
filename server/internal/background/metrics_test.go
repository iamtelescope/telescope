package background

import (
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCountRun_OnlyASuccessMovesTheTimestamp(t *testing.T) {
	const worker = "metrics-test-worker"
	CountRun(worker, RunSkipped)
	CountRun(worker, RunError)
	var m dto.Metric
	require.NoError(t, workerLastSuccess.WithLabelValues(worker).Write(&m))
	assert.Zero(t, m.GetGauge().GetValue())

	before := time.Now().Unix()
	CountRun(worker, RunOK)
	require.NoError(t, workerLastSuccess.WithLabelValues(worker).Write(&m))
	assert.GreaterOrEqual(t, int64(m.GetGauge().GetValue()), before)

	for _, outcome := range []string{RunOK, RunSkipped, RunError} {
		var c dto.Metric
		require.NoError(t, workerRuns.WithLabelValues(worker, outcome).Write(&c))
		assert.Equal(t, 1.0, c.GetCounter().GetValue(), outcome)
	}
}
