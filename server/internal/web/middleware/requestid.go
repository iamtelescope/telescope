package middleware

import (
	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
)

const RequestIDHeader = "X-Request-ID"

const RequestIDContextKey = "request_id"

func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := c.GetHeader(RequestIDHeader)
		if !common.ValidRequestID(id) {
			id = common.NewRequestID()
		}
		c.Set(RequestIDContextKey, id)
		c.Request = c.Request.WithContext(common.WithRequestID(c.Request.Context(), id))
		c.Writer.Header().Set(RequestIDHeader, id)
		c.Next()
	}
}

func AuditMeta() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request = c.Request.WithContext(audit.WithMeta(c.Request.Context(), audit.Meta{
			Via:       audit.ViaUI,
			IP:        c.ClientIP(),
			UserAgent: c.Request.UserAgent(),
			RequestID: c.GetString(RequestIDContextKey),
		}))
		c.Next()
	}
}
