package query

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

var (
	streamsOpen = observability.GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_tail_streams_open",
		Help: "Open TailLogs streams, by source kind.",
	}, "kind")
	gapsSent = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_tail_gaps_total",
		Help: "Gaps sent on TailLogs streams, by reason: bytes_limit, slow_client, backlog, stream_failed or targets_limit.",
	}, "reason")
)
