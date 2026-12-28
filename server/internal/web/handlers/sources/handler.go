package sources

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/grantable"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type LogReader interface {
	ReadLogs(ctx context.Context, u model.Principal, req querydomain.LogsRequest) (querydomain.LogsPage, map[string]string, error)
}

type Handler struct {
	svc  sourcesdomain.Service
	logs LogReader
}

func NewHandler(svc sourcesdomain.Service, logs LogReader) *Handler {
	return &Handler{svc: svc, logs: logs}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/sources", h.getPage)
	r.POST("/ui/v1/sources", h.postCreate)
	r.GET("/ui/v1/sources/:slug", h.getOne)
	r.PATCH("/ui/v1/sources/:slug", h.patchOne)
	r.DELETE("/ui/v1/sources/:slug", h.deleteOne)
	r.POST("/ui/v1/sources/:slug/unmanage", h.postUnmanage)
	r.GET("/ui/v1/sources/:slug/role-bindings", h.getRoleBindings)
	r.GET("/ui/v1/sources/:slug/grantable-roles", h.getGrantableRoles)
	r.POST("/ui/v1/sources/:slug/grant-role", h.postGrantRole)
	r.POST("/ui/v1/sources/:slug/revoke-role", h.postRevokeRole)
	r.POST("/ui/v1/sources/:slug/unmanage-role", h.postUnmanageRole)
	r.POST("/ui/v1/sources/:slug/data", h.postFetchData)
	r.POST("/ui/v1/sources/:slug/data/next", h.postFetchDataNext)
	r.POST("/ui/v1/sources/:slug/graph-data", h.postFetchGraphData)
	r.POST("/ui/v1/sources/:slug/facets", h.postFetchFacets)
	r.GET("/ui/v1/sources/:slug/context-columns-data", h.getContextColumnsData)
	r.GET("/ui/v1/sources/:slug/metadata-status", h.getMetadataStatus)
	r.GET("/ui/v1/sources/:slug/collection", h.getCollection)
	r.GET("/ui/v1/sources/:slug/collected-pods", h.getCollectedPods)
	r.GET("/ui/v1/sources/:slug/status", h.getStatus)
	r.POST("/ui/v1/sources/:slug/autocomplete", h.postAutocomplete)
	r.POST("/ui/v1/sources/:slug/json-keys", h.postJSONKeys)
	r.POST("/ui/v1/sources/:slug/data-and-graph", h.postFetchDataAndGraph)
	r.POST("/ui/v1/sources/:slug/context-column-data", h.postContextColumnData)
	r.POST("/ui/v1/sources/:slug/scope-values", h.postScopeValues)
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

func (h *Handler) getPage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	res, err := h.svc.ListPage(c.Request.Context(), u, sourcesdomain.ListQuery{
		Search: params.Search,
		Access: sourcesdomain.ListAccess(c.Query("access")),
		Type:   c.Query("type"),
		Sort:   params.Sort,
		Page:   params.Page,
	})
	if err != nil {
		if weblist.RespondInvalid(c, err) {
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, toSourceResponse)))
}

func (h *Handler) getOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return
	}
	src, err := h.svc.Get(c.Request.Context(), u, slug)
	if err != nil {
		if errors.Is(err, sourcesdomain.ErrNotFound) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toSourceResponse(src)))
}

func (h *Handler) patchOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return
	}
	var in sourceRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	kind := in.Kind
	if kind == "" {
		current, err := h.svc.Get(c.Request.Context(), u, slug)
		if err != nil {
			if errors.Is(err, sourcesdomain.ErrNotFound) {
				c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
				return
			}
			webresp.Internal(c, err)
			return
		}
		kind = current.Kind
	}
	input, formatErrs := in.toDomain(kind)
	if len(formatErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
		return
	}
	out, fieldErrs, err := h.svc.Update(c.Request.Context(), u, slug, input, patch.All())
	if err != nil {
		switch {
		case errors.Is(err, sourcesdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, sourcesdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(updatedResponse{Slug: out.Slug, Warnings: out.Warnings}))
}

func (h *Handler) postUnmanage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, fieldErrs, err := h.svc.Update(webresp.Unmanaging(c), u, c.Param("slug"), sourcesdomain.Input{ManagedBy: webresp.NoManager()}, patch.Of())
	switch {
	case errors.Is(err, sourcesdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, sourcesdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
	case err != nil:
		webresp.Internal(c, err)
	case len(fieldErrs) > 0:
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
	default:
		webresp.Unmanaged(c)
	}
}

func (h *Handler) postUnmanageRole(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var in roleMutationRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	_, err := h.svc.SetRoleManager(webresp.Unmanaging(c), u, c.Param("slug"), in.toDomain(), "")
	switch {
	case err == nil:
		webresp.Unmanaged(c)
	case webresp.NotCovered(c, err):
	case errors.Is(err, rolebinding.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("Grant does not exist"))
	case errors.Is(err, sourcesdomain.ErrNotFound), errors.Is(err, sourcesdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
	default:
		webresp.Internal(c, err)
	}
}

func (h *Handler) deleteOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	if slug == "" {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid slug"))
		return
	}
	if err := h.svc.Delete(c.Request.Context(), u, slug, ""); err != nil {
		switch {
		case errors.Is(err, sourcesdomain.ErrUsedByScope):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.UsedByScopeMessage))
		case errors.Is(err, sourcesdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, sourcesdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("source "+slug+" has been deleted"))
}

func (h *Handler) getGrantableRoles(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	roles, err := h.svc.GrantableRoles(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		if errors.Is(err, sourcesdomain.ErrNotFound) || errors.Is(err, sourcesdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(grantable.From(roles)))
}

func (h *Handler) getRoleBindings(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	rows, err := h.svc.ListRoleBindings(c.Request.Context(), u, c.Param("slug"), sourcesdomain.RoleBindingQuery{
		Subject: c.Query("subject"),
		Search:  params.Search,
		Sort:    params.Sort,
		Page:    params.Page,
	})
	if err != nil {
		if errors.Is(err, sourcesdomain.ErrNotFound) || errors.Is(err, sourcesdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
			return
		}
		if weblist.RespondInvalid(c, err) {
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(rows, toRoleBindingResponse)))
}

func (h *Handler) postGrantRole(c *gin.Context) {
	h.mutateRoleHandler(c, true)
}

func (h *Handler) postRevokeRole(c *gin.Context) {
	h.mutateRoleHandler(c, false)
}

func (h *Handler) mutateRoleHandler(c *gin.Context, grant bool) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	var in roleMutationRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	var (
		changed   bool
		fieldErrs sourcesdomain.FieldErrors
		err       error
	)
	if grant {
		_, changed, fieldErrs, err = h.svc.GrantRole(c.Request.Context(), u, slug, in.toDomain())
	} else {
		changed, fieldErrs, err = h.svc.RevokeRole(c.Request.Context(), u, slug, in.toDomain())
	}
	if webresp.NotCovered(c, err) {
		return
	}
	if err != nil {
		if errors.Is(err, sourcesdomain.ErrNotFound) || errors.Is(err, sourcesdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(sourcesdomain.NotFoundMessage))
			return
		}
		webresp.Internal(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	var msg string
	switch {
	case grant && changed:
		msg = "Role has been granted"
	case grant && !changed:
		msg = "Grant already exist"
	case !grant && changed:
		msg = "Grant has been revoked"
	default:
		msg = "Grant does not exist"
	}
	c.JSON(http.StatusOK, response.New().AddMessage(msg))
}

func (h *Handler) postCreate(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var in sourceRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	input, formatErrs := in.toDomain(in.Kind)
	if len(formatErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
		return
	}
	out, fieldErrs, err := h.svc.Create(c.Request.Context(), u, input)
	if err != nil {
		switch {
		case errors.Is(err, sourcesdomain.ErrSlugTaken):
			c.JSON(http.StatusOK, response.New().MarkInvalid(sourcesdomain.FieldErrors{"slug": sourcesdomain.SlugTakenMessage}, nil))
		case errors.Is(err, sourcesdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(newSlugResponse{Slug: out.Slug}))
}
