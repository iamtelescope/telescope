package version

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/version"
)

type Handler struct{}

func NewHandler() *Handler {
	return &Handler{}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/version", h.getVersion)
}

type versionResponse struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
}

func (h *Handler) getVersion(c *gin.Context) {
	c.JSON(http.StatusOK, response.New().WithData(versionResponse{
		Version: version.Version,
		Commit:  version.Commit,
	}))
}
