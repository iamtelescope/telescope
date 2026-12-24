package users

import (
	"context"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type WhoamiStore interface {
	rbac.GlobalRBACStore
	GetUserWithGroupsByID(ctx context.Context, id int64) (store.UserWithGroups, error)
}

type Handler struct {
	svc usersdomain.Service

	perms WhoamiStore
}

func NewHandler(svc usersdomain.Service, perms WhoamiStore) *Handler {
	return &Handler{svc: svc, perms: perms}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/auth/whoami", h.getWhoami)

	r.POST("/ui/v1/rbac/users", h.postCreateUser)
	r.POST("/ui/v1/rbac/users/:username/set-active", h.postSetUserActive)
	r.POST("/ui/v1/rbac/users/:username/regenerate-invite", h.postRegenerateInvite)
	r.POST("/ui/v1/rbac/users/:username/unmanage", h.postUnmanage)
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

func (h *Handler) getWhoami(c *gin.Context) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized,
			response.New().MarkFailedMessage("authentication required"))
		return
	}

	u, err := h.svc.GetByID(c.Request.Context(), info.ID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			c.AbortWithStatusJSON(http.StatusUnauthorized,
				response.New().MarkFailedMessage("session user not found"))
			return
		}

		webresp.Internal(c, err)
		return
	}

	perms, err := rbac.GlobalPermissionsFor(c.Request.Context(), h.perms, model.PrincipalFrom(info))
	if err != nil {
		webresp.Internal(c, err)
		return
	}

	withGroups, err := h.perms.GetUserWithGroupsByID(c.Request.Context(), u.ID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		webresp.Internal(c, err)
		return
	}

	groups := make([]whoamiGroup, 0, len(withGroups.Groups))
	for _, g := range withGroups.Groups {
		groups = append(groups, whoamiGroup{Slug: g.Slug, Name: g.Name})
	}

	c.JSON(http.StatusOK, response.New().WithData(toWhoamiResponse(u, perms, groups)))
}

func (h *Handler) postCreateUser(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}

	var in createUserRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}

	result, fieldErrs, err := h.svc.CreateInvited(c.Request.Context(), caller, in.toDomain())
	if errors.Is(err, usersdomain.ErrUsernameTaken) {
		fieldErrs, err = usersdomain.FieldErrors{"username": "this username is already taken"}, nil
	}
	if err != nil {
		if errors.Is(err, usersdomain.ErrForbidden) {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
			return
		}
		webresp.Internal(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}

	c.JSON(http.StatusOK, response.New().WithData(toCreatedUserResponse(result)))
}

func domainActionError(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	switch {
	case webresp.NotCovered(c, err):
	case errors.Is(err, usersdomain.ErrForbidden):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, usersdomain.ErrCannotActOnSelf):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("cannot perform this action on your own account"))
	case errors.Is(err, usersdomain.ErrNotLocalUser):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("only local users can be issued an invite code"))
	case errors.Is(err, usersdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("user not found"))
	default:
		webresp.Internal(c, err)
	}
	return true
}

func (h *Handler) postSetUserActive(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	var in setUserActiveRequest
	if err := c.ShouldBindJSON(&in); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}

	if _, err := h.svc.SetActive(c.Request.Context(), caller, c.Param("username"), in.IsActive, ""); domainActionError(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New())
}

func (h *Handler) postRegenerateInvite(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	result, err := h.svc.RegenerateInvite(c.Request.Context(), caller, c.Param("username"), "")
	if domainActionError(c, err) {
		return
	}

	c.JSON(http.StatusOK, response.New().WithData(regeneratedInviteResponse{InviteCode: result.Code}))
}

func (h *Handler) postUnmanage(c *gin.Context) {
	caller, ok := h.caller(c)
	if !ok {
		return
	}
	if _, _, err := h.svc.SetManager(webresp.Unmanaging(c), caller, c.Param("username"), "", ""); domainActionError(c, err) {
		return
	}
	webresp.Unmanaged(c)
}
