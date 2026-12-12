package middleware

import (
	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/rbac"
)

func RoleBook() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request = c.Request.WithContext(rbac.WithRoleBook(c.Request.Context()))
		c.Next()
	}
}
