package background

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	RunOK      = "ok"
	RunSkipped = "skipped"
	RunError   = "error"
)

var (
	workerRuns = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_worker_runs_total",
		Help: "Runs of a periodic background worker, by outcome: ok, skipped (another process holds its lease) or error.",
	}, "worker", "outcome")
	workerLastSuccess = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_worker_last_success_timestamp_seconds",
		Help: "When a periodic background worker last finished a run without error, as a Unix time.",
	}, "worker")
)

func CountRun(worker, outcome string) {
	workerRuns.WithLabelValues(worker, outcome).Inc()
	if outcome == RunOK {
		workerLastSuccess.WithLabelValues(worker).Set(float64(time.Now().Unix()))
	}
}
