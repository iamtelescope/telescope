package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func counterValue(t *testing.T, c prometheus.Counter) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, c.Write(&m))
	return m.GetCounter().GetValue()
}

func TestMetrics_CountByRouteTemplateNotPath(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(Metrics())
	engine.GET("/metrics-test/sources/:slug", func(c *gin.Context) { c.Status(http.StatusTeapot) })

	route := "/metrics-test/sources/:slug"
	before := counterValue(t, httpRequests.WithLabelValues(route, "GET", "418"))
	for _, slug := range []string{"a", "b", "c"} {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/metrics-test/sources/"+slug, nil))
	}
	assert.Equal(t, before+3, counterValue(t, httpRequests.WithLabelValues(route, "GET", "418")))
	for _, slug := range []string{"a", "b", "c"} {
		assert.Zero(t, counterValue(t, httpRequests.WithLabelValues("/metrics-test/sources/"+slug, "GET", "418")),
			"the slug never becomes a label value")
	}

	unmatched := counterValue(t, httpRequests.WithLabelValues(unmatchedRoute, "other", "404"))
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("BREW", "/no/such/path", nil))
	assert.Equal(t, unmatched+1, counterValue(t, httpRequests.WithLabelValues(unmatchedRoute, "other", "404")),
		"an unknown path and an unknown method each fold into one label value")
}
