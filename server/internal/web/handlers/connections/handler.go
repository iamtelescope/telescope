package connections

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/grantable"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type ConnectionTester interface {
	TestExistingConnection(ctx context.Context, caller model.Principal, slug string, in servicesdomain.ConnectionOverrides, rt connsdomain.Retarget) (datasources.TestConnectionResult, datasources.FieldErrors, error)
	ListContexts(ctx context.Context, caller model.Principal, target servicesdomain.ContextTarget) (datasources.ContextList, datasources.FieldErrors, error)
	TestContext(ctx context.Context, caller model.Principal, target servicesdomain.ContextTarget, name string) (datasources.ContextTestResult, datasources.FieldErrors, error)
}

const maxTestBodyBytes = 2 << 20

type Handler struct {
	svc    connsdomain.Service
	tester ConnectionTester
}

func NewHandler(svc connsdomain.Service, tester ConnectionTester) *Handler {
	return &Handler{svc: svc, tester: tester}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/connections", h.getPage)
	r.POST("/ui/v1/connections", h.postCreate)
	r.GET("/ui/v1/connections/:slug", h.getOne)
	r.PATCH("/ui/v1/connections/:slug", h.patchOne)
	r.DELETE("/ui/v1/connections/:slug", h.deleteOne)
	r.POST("/ui/v1/connections/:slug/unmanage", h.postUnmanage)
	r.POST("/ui/v1/connections/:slug/test", h.postTest)
	r.POST("/ui/v1/connections/:slug/contexts", h.postContexts)
	r.POST("/ui/v1/connections/:slug/test-context", h.postTestContext)
	r.POST("/ui/v1/services/list-contexts/:kind", h.postContexts)
	r.POST("/ui/v1/services/test-context/:kind", h.postTestContext)
	r.GET("/ui/v1/connections/:slug/role-bindings", h.getRoleBindings)
	r.GET("/ui/v1/connections/:slug/grantable-roles", h.getGrantableRoles)
	r.POST("/ui/v1/connections/:slug/grant-role", h.postGrantRole)
	r.POST("/ui/v1/connections/:slug/revoke-role", h.postRevokeRole)
	r.POST("/ui/v1/connections/:slug/unmanage-role", h.postUnmanageRole)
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
	res, err := h.svc.ListPage(c.Request.Context(), u, connsdomain.ListQuery{
		Search: params.Search,
		Access: connsdomain.ListAccess(c.Query("access")),
		Kind:   c.Query("kind"),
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
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(res, toPageEntryResponse)))
}

func (h *Handler) getOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	conn, err := h.svc.Get(c.Request.Context(), u, slug)
	if err != nil {
		if errors.Is(err, connsdomain.ErrNotFound) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toConnectionResponse(conn)))
}

func (h *Handler) postCreate(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var in connectionRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	input, formatErrs := in.toDomain()
	if len(formatErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
		return
	}
	created, fieldErrs, err := h.svc.Create(c.Request.Context(), u, input)
	if err != nil {
		switch {
		case errors.Is(err, connsdomain.ErrSlugTaken):
			c.JSON(http.StatusOK, response.New().MarkInvalid(connsdomain.FieldErrors{"slug": connsdomain.SlugTakenMessage}, nil))
		case errors.Is(err, connsdomain.ErrInsufficientPermissions):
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
	c.JSON(http.StatusOK, response.New().WithData(newSlugResponse{Slug: created.Slug}))
}

func (h *Handler) patchOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	var in connectionRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	input, formatErrs := in.toDomain()
	if len(formatErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
		return
	}
	out, fieldErrs, err := h.svc.Update(c.Request.Context(), u, slug, input, patch.All(), connsdomain.RetargetIfPermitted)
	if updateFailed(c, fieldErrs, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(newSlugResponse{Slug: out.Slug}))
}

func updateFailed(c *gin.Context, fieldErrs connsdomain.FieldErrors, err error) bool {
	switch {
	case errors.Is(err, connsdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, connsdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
	case err != nil:
		webresp.Internal(c, err)
	case len(fieldErrs) > 0:
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
	default:
		return false
	}
	return true
}

func (h *Handler) postUnmanage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, fieldErrs, err := h.svc.Update(webresp.Unmanaging(c), u, c.Param("slug"),
		connsdomain.Input{ManagedBy: webresp.NoManager()}, patch.Of(), connsdomain.RetargetIfPermitted)
	if updateFailed(c, fieldErrs, err) {
		return
	}
	webresp.Unmanaged(c)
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
	case errors.Is(err, connsdomain.ErrNotFound), errors.Is(err, connsdomain.ErrInsufficientPermissions):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
	default:
		webresp.Internal(c, err)
	}
}

func (h *Handler) postTest(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	_, overrides, ok := h.testInput(c, u, slug, "")
	if !ok {
		return
	}
	data, fieldErrs, err := h.tester.TestExistingConnection(c.Request.Context(), u, slug, overrides, connsdomain.RetargetIfPermitted)
	writeTest(c, data, fieldErrs, err)
}

func (h *Handler) getGrantableRoles(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	roles, err := h.svc.GrantableRoles(c.Request.Context(), u, c.Param("slug"))
	if err != nil {
		if errors.Is(err, connsdomain.ErrNotFound) || errors.Is(err, connsdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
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
	rows, err := h.svc.ListRoleBindings(c.Request.Context(), u, c.Param("slug"), connsdomain.RoleBindingQuery{
		Subject: c.Query("subject"),
		Search:  params.Search,
		Sort:    params.Sort,
		Page:    params.Page,
	})
	if err != nil {
		if errors.Is(err, connsdomain.ErrNotFound) || errors.Is(err, connsdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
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
	h.mutateRole(c, true)
}

func (h *Handler) postRevokeRole(c *gin.Context) {
	h.mutateRole(c, false)
}

func (h *Handler) mutateRole(c *gin.Context, grant bool) {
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
		fieldErrs connsdomain.FieldErrors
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
		if errors.Is(err, connsdomain.ErrNotFound) || errors.Is(err, connsdomain.ErrInsufficientPermissions) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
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

func (h *Handler) deleteOne(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	sourceCount, err := h.svc.Delete(c.Request.Context(), u, slug, "")
	if err != nil {
		switch {
		case errors.Is(err, connsdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, connsdomain.ErrNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
		case errors.Is(err, connsdomain.ErrInUse):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(
				fmt.Sprintf("connection in use by %d source(s)", sourceCount)))
		default:
			webresp.Internal(c, err)
		}
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("connection deleted"))
}
