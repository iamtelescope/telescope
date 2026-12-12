package guardrails

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

var refusals = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_guardrail_refusals_total",
	Help: "Reads a guardrail refused, by the connection or source whose limit it was and the limit. Calls a system guardrail refused have the resource kind system and no resource.",
}, "resource_kind", "resource", "limit")

func countRefusal(r Resource, limit string) {
	refusals.WithLabelValues(string(r.Kind), r.Name, limit).Inc()
}
