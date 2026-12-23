package webresp

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/response"
)

const genericInternalMessage = "internal server error"

const IgnoreManagerHeader = "X-Telescope-Ignore-Manager"

type managedRefusal struct {
	Manager string `json:"manager"`
}

func Internal(c *gin.Context, err error) {
	if body, ok := managedElsewhere(err); ok {
		c.JSON(http.StatusOK, body)
		return
	}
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
	if body, ok := managedElsewhere(err); ok {
		c.AbortWithStatusJSON(http.StatusOK, body)
		return
	}
	if err != nil {
		_ = c.Error(err)
	}
	c.AbortWithStatusJSON(http.StatusOK, response.New().MarkFailedMessage(genericInternalMessage))
}

func managedElsewhere(err error) (*response.UIResponse, bool) {
	var elsewhere *managed.ElsewhereError
	if !errors.As(err, &elsewhere) {
		return nil, false
	}
	data := map[string]managedRefusal{"managed": {Manager: elsewhere.By}}
	return response.New().WithData(data).MarkFailedMessage(elsewhere.Error()), true
}

func IgnoreManager() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/ui/v1/") && c.GetHeader(IgnoreManagerHeader) == "true" {
			c.Request = c.Request.WithContext(managed.WithIgnore(c.Request.Context(), true))
		}
		c.Next()
	}
}
