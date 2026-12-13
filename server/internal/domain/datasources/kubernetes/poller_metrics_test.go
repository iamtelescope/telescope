package kubernetes

import (
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
)

func stateOf(t *testing.T, source, kctx, state string) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, pollerContextState.WithLabelValues(source, kctx, state).Write(&m))
	return m.GetGauge().GetValue()
}

func TestPollerMetrics_OneStateAtATimeAndGoneWhenStopped(t *testing.T) {
	w := &ctxWorker{source: "metrics-k8s", kctx: "prod-eu"}
	w.reportState(store.K8sContextStateSyncing, nil)
	assert.Equal(t, 1.0, stateOf(t, w.source, w.kctx, store.K8sContextStateSyncing))

	readyAt := time.Unix(1_700_000_000, 0)
	w.reportState(store.K8sContextStateReady, &readyAt)
	assert.Equal(t, 0.0, stateOf(t, w.source, w.kctx, store.K8sContextStateSyncing))
	assert.Equal(t, 1.0, stateOf(t, w.source, w.kctx, store.K8sContextStateReady))
	var m dto.Metric
	require.NoError(t, pollerLastReady.WithLabelValues(w.source, w.kctx).Write(&m))
	assert.Equal(t, 1_700_000_000.0, m.GetGauge().GetValue())

	w.forgetMetrics()
	assert.False(t, pollerContextState.DeleteLabelValues(w.source, w.kctx, store.K8sContextStateReady),
		"a stopped context leaves no state series behind")
	assert.False(t, pollerLastReady.DeleteLabelValues(w.source, w.kctx))
}
