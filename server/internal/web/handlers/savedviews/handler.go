package savedviews

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type Handler struct {
	svc svdomain.Service
}

func NewHandler(svc svdomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/sources/:slug/saved-views", h.getList)
	r.POST("/ui/v1/sources/:slug/saved-views", h.postCreate)
	r.GET("/ui/v1/sources/:slug/saved-views/:view_slug", h.getOne)
	r.PATCH("/ui/v1/sources/:slug/saved-views/:view_slug", h.patchOne)
	r.DELETE("/ui/v1/sources/:slug/saved-views/:view_slug", h.deleteOne)
	r.POST("/ui/v1/sources/:slug/saved-views/:view_slug/unmanage", h.postUnmanage)
}

func (h *Handler) caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized,
			response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func (h *Handler) getList(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	slug := c.Param("slug")
	rows, err := h.svc.List(c.Request.Context(), u, slug, svdomain.ListQuery{
		Search: params.Search,
		Sort:   params.Sort,
		Page:   params.Page,
	})
	if err != nil {
		if errors.Is(err, svdomain.ErrNotFound) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("source not found"))
			return
		}
		if weblist.RespondInvalid(c, err) {
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(rows, toSavedViewResponse)))
}

func (h *Handler) getOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	viewSlug := c.Param("view_slug")
	v, err := h.svc.Get(c.Request.Context(), u, slug, viewSlug)
	if err != nil {
		if errors.Is(err, svdomain.ErrNotFound) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("saved view not found"))
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toSavedViewResponse(v)))
}

func (h *Handler) postCreate(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	var in saveViewRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	input, fieldErrs := in.toDomain()
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	v, fieldErrs, err := h.svc.Create(c.Request.Context(), u, slug, input)
	if err != nil {
		switch {
		case errors.Is(err, svdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, svdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("source not found"))
		case errors.Is(err, svdomain.ErrLimitReached):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("saved view limit reached"))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toSavedViewResponse(v)).AddMessage("View has been created"))
}

func (h *Handler) patchOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	viewSlug := c.Param("view_slug")
	var in saveViewRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	input, fieldErrs := in.toDomain()
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	v, fieldErrs, err := h.svc.Update(c.Request.Context(), u, slug, viewSlug, input, patch.All())
	if err != nil {
		switch {
		case errors.Is(err, svdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, svdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("saved view not found"))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toSavedViewResponse(v)).AddMessage("View has been updated"))
}

func (h *Handler) postUnmanage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, fieldErrs, err := h.svc.Update(webresp.Unmanaging(c), u, c.Param("slug"), c.Param("view_slug"),
		svdomain.UpdateInput{ManagedBy: webresp.NoManager()}, patch.Of())
	switch {
	case errors.Is(err, svdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, svdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("saved view not found"))
	case err != nil:
		webresp.Internal(c, err)
	case len(fieldErrs) > 0:
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
	default:
		webresp.Unmanaged(c)
	}
}

func (h *Handler) deleteOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	viewSlug := c.Param("view_slug")
	if err := h.svc.Delete(c.Request.Context(), u, slug, viewSlug, ""); err != nil {
		switch {
		case errors.Is(err, svdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, svdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("saved view not found"))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("View "+viewSlug+" has been deleted"))
}
