package sources

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	outcomeOK       = "ok"
	outcomeInvalid  = "invalid"
	outcomeRefused  = "refused"
	outcomeTimeout  = "timeout"
	outcomeCanceled = "canceled"
	outcomeError    = "error"
)

var (
	sourceQueries = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_source_queries_total",
		Help: "Reads from data sources, by source, kind, operation and outcome: ok, invalid (the source rejected the query), refused (a guardrail), timeout, canceled (the caller went away) or error.",
	}, "source", "kind", "operation", "outcome")
	sourceQueryDuration = observability.HistogramVec(prometheus.HistogramOpts{
		Name:    "telescope_source_query_duration_seconds",
		Help:    "Time a read from a data source took, by source, kind and operation. Reads a guardrail refused are not timed.",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, "source", "kind", "operation")
)
