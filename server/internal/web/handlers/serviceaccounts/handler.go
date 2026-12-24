package serviceaccounts

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/grantable"
	tokenshandler "github.com/iamtelescope/telescope/internal/web/handlers/apitokens"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type Handler struct {
	svc sadomain.Service
}

func NewHandler(svc sadomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/service-accounts", h.getList)
	r.POST("/ui/v1/service-accounts", h.postCreate)
	r.GET("/ui/v1/service-accounts/:slug", h.getOne)
	r.PATCH("/ui/v1/service-accounts/:slug", h.patchOne)
	r.DELETE("/ui/v1/service-accounts/:slug", h.deleteOne)
	r.POST("/ui/v1/service-accounts/:slug/unmanage", h.postUnmanage)
	r.GET("/ui/v1/service-accounts/:slug/role-bindings", h.getRoleBindings)
	r.GET("/ui/v1/service-accounts/:slug/grantable-roles", h.getGrantableRoles)
	r.POST("/ui/v1/service-accounts/:slug/grant-role", h.postGrantRole)
	r.POST("/ui/v1/service-accounts/:slug/revoke-role", h.postRevokeRole)
	r.POST("/ui/v1/service-accounts/:slug/unmanage-role", h.postUnmanageRole)
	r.GET("/ui/v1/service-accounts/:slug/grants", h.getGrants)
	r.GET("/ui/v1/service-accounts/:slug/tokens", h.getTokens)
	r.POST("/ui/v1/service-accounts/:slug/tokens", h.postToken)
	r.POST("/ui/v1/service-accounts/:slug/tokens/delete", h.postDeleteTokens)
	r.GET("/ui/v1/service-accounts/:slug/orphaned-service-accounts", h.getOrphanedByChange)
	r.GET("/ui/v1/rbac/users/:username/orphaned-service-accounts", h.getOrphanedByUser)
	r.GET("/ui/v1/rbac/groups/:slug/orphaned-service-accounts", h.getOrphanedByGroup)
}

func caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized,
			response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func failed(c *gin.Context, err error) bool {
	switch {
	case err == nil:
		return false
	case webresp.NotCovered(c, err):
	case errors.Is(err, rolebinding.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("Grant does not exist"))
	case errors.Is(err, sadomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("service account not found"))
	case errors.Is(err, sadomain.ErrNoOwner):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("user or group not found"))
	case errors.Is(err, sadomain.ErrDisabled):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("service account is disabled: enable it before issuing tokens"))
	case errors.Is(err, sadomain.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, response.New().MarkFailedMessage("insufficient permissions"))
	case weblist.RespondInvalid(c, err):
	default:
		webresp.Internal(c, err)
	}
	return true
}

func (h *Handler) getList(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	rows, err := h.svc.ListPage(c.Request.Context(), u, sadomain.ListQuery{
		Mine:   c.Query("mine") == "true",
		Search: params.Search,
		Sort:   params.Sort,
		Page:   params.Page,
	})
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(rows, toAccountResponse)))
}

func (h *Handler) postCreate(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body createRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	out, fields, err := h.svc.Create(c.Request.Context(), u, sadomain.CreateInput{Slug: body.Slug, Description: body.Description})
	if errors.Is(err, sadomain.ErrSlugTaken) {
		fields, err = sadomain.FieldErrors{"slug": "this slug is already taken"}, nil
	}
	if failed(c, err) {
		return
	}
	if len(fields) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toAccountResponse(out)).
		AddMessage("Service account "+out.Slug+" has been created"))
}

func (h *Handler) getOne(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.svc.Get(c.Request.Context(), u, c.Param("slug"))
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toAccountResponse(out)))
}

func (h *Handler) patchOne(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body updateRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	out, fields, err := h.svc.Update(c.Request.Context(), u, c.Param("slug"), sadomain.UpdateInput{
		Description: body.Description, IsActive: body.IsActive,
	})
	if failed(c, err) {
		return
	}
	if len(fields) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toAccountResponse(out)).
		AddMessage("Service account "+out.Slug+" has been updated"))
}

func (h *Handler) postUnmanage(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	_, _, err := h.svc.Update(webresp.Unmanaging(c), u, c.Param("slug"), sadomain.UpdateInput{ManagedBy: webresp.NoManager()})
	if failed(c, err) {
		return
	}
	webresp.Unmanaged(c)
}

func (h *Handler) postUnmanageRole(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body roleMutationRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	if _, err := h.svc.SetRoleManager(webresp.Unmanaging(c), u, c.Param("slug"), body.toDomain(), ""); failed(c, err) {
		return
	}
	webresp.Unmanaged(c)
}

func (h *Handler) deleteOne(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	name := c.Param("slug")
	if failed(c, h.svc.Delete(c.Request.Context(), u, name, "")) {
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("Service account "+name+" has been deleted"))
}

func (h *Handler) getGrantableRoles(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	roles, err := h.svc.GrantableRoles(c.Request.Context(), u, c.Param("slug"))
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(grantable.From(roles)))
}

func (h *Handler) getRoleBindings(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	rows, err := h.svc.ListRoleBindings(c.Request.Context(), u, c.Param("slug"), sadomain.RoleBindingQuery{
		Subject: c.Query("subject"), Search: params.Search, Sort: params.Sort, Page: params.Page,
	})
	if failed(c, err) {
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
	u, ok := caller(c)
	if !ok {
		return
	}
	var body roleMutationRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	var (
		changed bool
		fields  sadomain.FieldErrors
		err     error
	)
	if grant {
		_, changed, fields, err = h.svc.GrantRole(c.Request.Context(), u, c.Param("slug"), body.toDomain())
		var cycle *sadomain.CycleError
		if errors.As(err, &cycle) {
			fields, err = sadomain.FieldErrors{"subject": cycle.Message}, nil
		}
	} else {
		changed, fields, err = h.svc.RevokeRole(c.Request.Context(), u, c.Param("slug"), body.toDomain())
	}
	if failed(c, err) {
		return
	}
	if len(fields) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	var msg string
	switch {
	case grant && changed:
		msg = "Role has been granted"
	case grant:
		msg = "Grant already exist"
	case changed:
		msg = "Grant has been revoked"
	default:
		msg = "Grant does not exist"
	}
	c.JSON(http.StatusOK, response.New().AddMessage(msg))
}

func (h *Handler) getGrants(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	rows, err := h.svc.ListGrants(c.Request.Context(), u, c.Param("slug"), sadomain.GrantQuery{
		Search: params.Search, Sort: params.Sort, Page: params.Page,
	})
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(rows, toGrantResponse)))
}

func (h *Handler) getTokens(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	rows, err := h.svc.ListTokens(c.Request.Context(), u, c.Param("slug"), tokensdomain.ListQuery{
		Search: params.Search, Sort: params.Sort, Page: params.Page,
	})
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(rows, tokenshandler.ToTokenResponse)))
}

func (h *Handler) postToken(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body tokenshandler.CreateTokenRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	tok, fields, err := h.svc.CreateToken(c.Request.Context(), u, c.Param("slug"), body.Input())
	if errors.Is(err, sadomain.ErrNotFound) || errors.Is(err, sadomain.ErrForbidden) || errors.Is(err, sadomain.ErrDisabled) {
		failed(c, err)
		return
	}
	tokenshandler.RespondCreated(c, tok, fields, err)
}

func (h *Handler) postDeleteTokens(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	var body tokenshandler.DeleteTokensRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	if failed(c, h.svc.DeleteTokens(c.Request.Context(), u, c.Param("slug"), body.Slugs)) {
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("API tokens have been deleted"))
}

type orphanedResponse struct {
	ServiceAccounts []string `json:"service_accounts"`
	Hidden          int      `json:"hidden"`
}

func (h *Handler) getOrphanedByChange(c *gin.Context) {
	u, ok := caller(c)
	if !ok {
		return
	}
	change := sadomain.AccountChange{Disable: c.Query("disable") == "true"}
	for _, owner := range c.QueryArray("owner") {
		kind, name, _ := strings.Cut(owner, ":")
		change.Owners = append(change.Owners, sadomain.Subject{Kind: kind, Name: name})
	}
	out, err := h.svc.OrphanedByChange(c.Request.Context(), u, c.Param("slug"), change)
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(orphanedResponse{ServiceAccounts: out.Names, Hidden: out.Hidden}))
}

func (h *Handler) getOrphanedByUser(c *gin.Context) {
	h.orphaned(c, sadomain.OrphanQuery{Username: c.Param("username")})
}

func (h *Handler) getOrphanedByGroup(c *gin.Context) {
	h.orphaned(c, sadomain.OrphanQuery{GroupSlug: c.Param("slug")})
}

func (h *Handler) orphaned(c *gin.Context, q sadomain.OrphanQuery) {
	u, ok := caller(c)
	if !ok {
		return
	}
	out, err := h.svc.OrphanedBy(c.Request.Context(), u, q)
	if failed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(orphanedResponse{ServiceAccounts: out.Names, Hidden: out.Hidden}))
}
