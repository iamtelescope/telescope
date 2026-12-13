package kubernetes

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
	"github.com/iamtelescope/telescope/internal/store"
)

var pollerStates = []string{
	store.K8sContextStateSyncing,
	store.K8sContextStateReady,
	store.K8sContextStateDegraded,
	store.K8sContextStateError,
}

var (
	pollerContextState = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_k8s_poller_context_state",
		Help: "1 for the state a polled Kubernetes context is in, 0 for the others: syncing, ready, degraded or error.",
	}, "source", "context", "state")
	pollerLastReady = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_k8s_poller_last_ready_timestamp_seconds",
		Help: "When a polled Kubernetes context last finished its first full list and became ready, as a Unix time.",
	}, "source", "context")
	pollerWatchFailures = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_k8s_poller_watch_failures_total",
		Help: "List and watch calls to a Kubernetes context that failed, by resource.",
	}, "source", "context", "resource")
	pollerFlushFailures = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_k8s_poller_flush_failures_total",
		Help: "Writes of polled Kubernetes metadata to the database that failed, by resource.",
	}, "source", "context", "resource")
)

func (w *ctxWorker) reportState(state string, readyAt *time.Time) {
	for _, s := range pollerStates {
		v := 0.0
		if s == state {
			v = 1
		}
		pollerContextState.WithLabelValues(w.source, w.kctx, s).Set(v)
	}
	if readyAt != nil {
		pollerLastReady.WithLabelValues(w.source, w.kctx).Set(float64(readyAt.Unix()))
	}
}

func (w *ctxWorker) forgetMetrics() {
	labels := prometheus.Labels{"source": w.source, "context": w.kctx}
	pollerContextState.DeletePartialMatch(labels)
	pollerLastReady.DeletePartialMatch(labels)
}
