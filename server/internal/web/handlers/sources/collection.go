package sources

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/weblist"
)

func (h *Handler) getCollection(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	data, err := h.svc.GetCollectionStatus(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		h.writeFetchErr(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}

func (h *Handler) getCollectedPods(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	pods, err := h.svc.ListCollectedPods(c.Request.Context(), u, c.Param("slug"), datasources.CollectedPodsQuery{
		Search: params.Search, Sort: params.Sort, Page: params.Page,
	})
	if err != nil {
		if weblist.RespondInvalid(c, err) {
			return
		}
		h.writeFetchErr(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.Page[datasources.CollectedPod]{Items: pods.Items, Total: pods.Total}))
}
