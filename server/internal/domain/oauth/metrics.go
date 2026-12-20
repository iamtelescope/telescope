package oauth

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	revokedByUser        = "user"
	revokedByClient      = "client"
	revokedCodeReplay    = "code_replay"
	revokedRefreshReplay = "refresh_replay"
	revokedDeviceReplay  = "device_code_replay"
)

var revoked = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_mcp_connections_revoked_total",
	Help: "OAuth sign-ins revoked, MCP connections and telescopectl both, by reason: user (in the settings or through OAuthGrantService), client (the revocation endpoint), code_replay, device_code_replay or refresh_replay (a spent code, device code or refresh token was shown again). A password reset that revokes tokens is not counted here.",
}, "reason")

func countRevoked(reason string) {
	revoked.WithLabelValues(reason).Inc()
}

const (
	documentFetched = "fetched"
	documentCached  = "cached"
	documentRefused = "refused"
	documentFailed  = "failed"
	documentBusy    = "busy"
)

var documents = observability.CounterVec(prometheus.CounterOpts{
	Name: "telescope_oauth_client_documents_total",
	Help: "Lookups of the metadata document of an OAuth client, by outcome: fetched (loaded and accepted), cached (answered from memory), refused (the address or the document was not accepted), failed (the request was canceled) or busy (too many fetches at once).",
}, "outcome")

func countDocument(outcome string) {
	documents.WithLabelValues(outcome).Inc()
}
