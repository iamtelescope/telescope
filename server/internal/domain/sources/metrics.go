package sources

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	outcomeOK       = "ok"
	outcomePartial  = "partial"
	outcomeInvalid  = "invalid"
	outcomeRefused  = "refused"
	outcomeTimeout  = "timeout"
	outcomeCanceled = "canceled"
	outcomeError    = "error"
)

var (
	sourceQueries = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_source_queries_total",
		Help: "Reads from data sources, by source, kind, operation and outcome: ok, partial (the time ran out and the rows found before that were returned), invalid (the source rejected the query), refused (a guardrail), timeout (nothing was returned), canceled (the caller went away) or error.",
	}, "source", "kind", "operation", "outcome")
	sourceQueryDuration = observability.HistogramVec(prometheus.HistogramOpts{
		Name:    "telescope_source_query_duration_seconds",
		Help:    "Time a read from a data source took, by source, kind and operation. Reads a guardrail refused are not timed.",
		Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 120},
	}, "source", "kind", "operation")
	sourceSQLQueries = observability.HistogramVec(prometheus.HistogramOpts{
		Name:    "telescope_source_sql_queries",
		Help:    "SQL queries sent to ClickHouse or StarRocks for one read from a data source, by source, kind and operation. Reads that sent none are not counted.",
		Buckets: []float64{1, 2, 3, 4, 5, 6, 7, 8, 10, 12, 15, 20},
	}, "source", "kind", "operation")
)
