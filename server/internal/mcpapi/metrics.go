package mcpapi

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	outcomeServed          = "served"
	outcomeUnauthenticated = "unauthenticated"
	outcomeForbidden       = "forbidden"
	outcomeRateLimited     = "rate_limited"
	outcomeOrigin          = "origin"
	outcomeProtocol        = "protocol"
	outcomeMethod          = "method"
	outcomeError           = "error"
)

var requests = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_mcp_requests_total",
	Help: "Requests to the MCP endpoint, by outcome: served (passed every check and reached the protocol handler), unauthenticated (no token, or a token that is not accepted), forbidden (MCP is off, or the owner of the token has no permission to use it), rate_limited (the system MCP rate limit), origin (a browser origin that is not allowed), protocol (not the supported protocol revision), method (not a POST) or error (a check could not be made).",
}, "outcome")

func countRequest(outcome string) {
	requests.WithLabelValues(outcome).Inc()
}

const (
	toolOK       = "ok"
	toolRefused  = "refused"
	toolInvalid  = "invalid"
	toolTimeout  = "timeout"
	toolCanceled = "canceled"
	toolFailed   = "failed"
	toolPanic    = "panic"
	toolUnknown  = "unknown"

	unknownToolLabel = "unknown"
)

var toolCalls = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_mcp_tool_calls_total",
	Help: "Calls of MCP tools, by tool and outcome: ok, refused (the tool said no: a permission, a limit, an object that is not there), invalid (the arguments did not fit the tool), timeout, canceled (the client went away), failed (an internal error), panic or unknown (no such tool for this caller; the tool label is then unknown).",
}, "tool", "outcome")

var toolDuration = observability.HistogramVec(prometheus.HistogramOpts{
	Name:    "telescope_mcp_tool_duration_seconds",
	Help:    "How long a call of an MCP tool took, by tool.",
	Buckets: prometheus.ExponentialBuckets(0.01, 2.5, 10),
}, "tool")

var toolResponseBytes = observability.HistogramVec(prometheus.HistogramOpts{
	Name:    "telescope_mcp_tool_response_bytes",
	Help:    "The size of the text an MCP tool returned, by tool.",
	Buckets: prometheus.ExponentialBuckets(256, 4, 8),
}, "tool")

func observeTool(tool, outcome string, elapsed time.Duration, size int) {
	toolCalls.WithLabelValues(tool, outcome).Inc()
	if tool == unknownToolLabel {
		return
	}
	toolDuration.WithLabelValues(tool).Observe(elapsed.Seconds())
	toolResponseBytes.WithLabelValues(tool).Observe(float64(size))
}
