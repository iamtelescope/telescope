package middleware

import (
	"log/slog"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/observability"
)

// Routes whose URL carries a configured value rather than a resource id. For
// these the matched route template is logged instead of what was requested, so
// the value does not end up in ordinary request logs -- operators who can read
// logs are a wider audience than operators who should learn it.
//
// The raw path is kept everywhere else on purpose: a slug or an id in the log
// line is most of what makes it useful when tracing one request.
var sensitiveRoutes = map[string]struct{}{
	"/login/:login_path": {},
}

func Logging(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		logger.LogAttrs(c.Request.Context(), slog.LevelInfo, "http request",
			slog.String("method", c.Request.Method),
			slog.String("path", loggablePath(c)),
			slog.Int("status", c.Writer.Status()),
			observability.DurationMS(time.Since(start)),
		)
	}
}

func loggablePath(c *gin.Context) string {
	route := c.FullPath()
	if _, sensitive := sensitiveRoutes[route]; sensitive {
		return route
	}
	return c.Request.URL.Path
}
