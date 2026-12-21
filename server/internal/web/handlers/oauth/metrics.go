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

	endpointDeviceAuthorization = "device_authorization"
	endpointDeviceLookup        = "device_lookup"
	endpointDeviceApprove       = "device_approve"
	endpointDeviceDeny          = "device_deny"
	endpointDevice              = "token_device"

	outcomeOK        = "ok"
	outcomeRefused   = "refused"
	outcomeThrottled = "throttled"
	outcomeError     = "error"
	outcomePending   = "pending"
)

var requests = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_oauth_requests_total",
	Help: "Calls to the OAuth server, by endpoint (authorize, approve, deny, token_code, token_refresh, revoke, device_authorization, device_lookup, device_approve, device_deny, token_device) and outcome: ok, refused (the request or the grant was not accepted), pending (a device code that the user has not answered yet, or a poll that came too soon), throttled or error.",
}, "endpoint", "outcome")

func count(endpoint, outcome string) {
	requests.WithLabelValues(endpoint, outcome).Inc()
}
