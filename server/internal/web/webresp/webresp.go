package webresp

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/response"
)

const genericInternalMessage = "internal server error"

func Internal(c *gin.Context, err error) {
	if err != nil {
		_ = c.Error(err)
	}
	c.JSON(http.StatusOK, response.New().MarkFailedMessage(genericInternalMessage))
}

func NotCovered(c *gin.Context, err error) bool {
	var one *rbac.NotCoveredError
	var set *rbac.BindingsNotCoveredError
	var change *rbac.RoleChangeNotCoveredError
	switch {
	case errors.As(err, &one):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(one.Error()))
	case errors.As(err, &set):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(set.Error()))
	case errors.As(err, &change):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(change.Error()))
	default:
		return false
	}
	return true
}

func AbortInternal(c *gin.Context, err error) {
	if err != nil {
		_ = c.Error(err)
	}
	c.AbortWithStatusJSON(http.StatusOK, response.New().MarkFailedMessage(genericInternalMessage))
}
