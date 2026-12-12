package oauth

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	endpointAuthorize = "authorize"
	endpointApprove   = "approve"
	endpointDeny      = "deny"
	endpointCode      = "token_code"
	endpointRefresh   = "token_refresh"
	endpointRevoke    = "revoke"

	outcomeOK        = "ok"
	outcomeRefused   = "refused"
	outcomeThrottled = "throttled"
	outcomeError     = "error"
)

var requests = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_oauth_requests_total",
	Help: "Calls to the OAuth server for MCP clients, by endpoint (authorize, approve, deny, token_code, token_refresh, revoke) and outcome: ok, refused (the request or the grant was not accepted), throttled or error.",
}, "endpoint", "outcome")

func count(endpoint, outcome string) {
	requests.WithLabelValues(endpoint, outcome).Inc()
}
