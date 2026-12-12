package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// The largest body any endpoint legitimately carries is a kubeconfig, which
// the connection test endpoint already sized at 2 MiB. Handlers that need
// less wrap this again with their own smaller reader; nothing needs more.
const MaxBodyBytes = 2 << 20

// Without this every handler that binds JSON reads whatever it is sent, and
// most of them bind before they know whether the caller may touch the object
// at all.
func BodyLimit(limit int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Body != nil && c.Request.Body != http.NoBody {
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, limit)
		}
		c.Next()
	}
}
