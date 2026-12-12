package observability

import (
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/version"
)

func init() {
	GaugeVec(prometheus.GaugeOpts{
		Name: "telescope_build_info",
		Help: "Always 1. The build this process was made from is in the labels.",
	}, "version", "commit").WithLabelValues(version.Version, version.Commit).Set(1)
}
