package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/iamtelescope/telescope/internal/observability"
)

const unmatchedRoute = "unmatched"

var (
	httpRequests = observability.CounterVec(prometheus.CounterOpts{
		Name: "telescope_http_requests_total",
		Help: "HTTP requests served, by route template, method and status code.",
	}, "route", "method", "code")
	httpDuration = observability.HistogramVec(prometheus.HistogramOpts{
		Name:    "telescope_http_request_duration_seconds",
		Help:    "Time to serve an HTTP request, by route template and method.",
		Buckets: prometheus.DefBuckets,
	}, "route", "method")
)

var knownMethods = map[string]struct{}{
	http.MethodGet: {}, http.MethodHead: {}, http.MethodPost: {}, http.MethodPut: {},
	http.MethodPatch: {}, http.MethodDelete: {}, http.MethodOptions: {},
}

func Metrics() gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		route := c.FullPath()
		if route == "" {
			route = unmatchedRoute
		}
		method := c.Request.Method
		if _, ok := knownMethods[method]; !ok {
			method = "other"
		}
		httpRequests.WithLabelValues(route, method, strconv.Itoa(c.Writer.Status())).Inc()
		httpDuration.WithLabelValues(route, method).Observe(time.Since(start).Seconds())
	}
}
