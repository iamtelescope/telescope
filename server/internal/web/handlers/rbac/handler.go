package rbac

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web/grantable"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type Handler struct {
	svc   rbacdomain.Service
	roles rolesdomain.Service
}

func NewHandler(svc rbacdomain.Service, roles rolesdomain.Service) *Handler {
	return &Handler{svc: svc, roles: roles}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/rbac/simple-users", h.getSimpleUsers)
	r.GET("/ui/v1/rbac/users", h.getUsers)
	r.GET("/ui/v1/rbac/users/:username", h.getUser)
	r.POST("/ui/v1/rbac/users/:username/grant-role", h.postUserGrantRole)
	r.POST("/ui/v1/rbac/users/:username/revoke-role", h.postUserRevokeRole)
	r.POST("/ui/v1/rbac/users/:username/unmanage-role", h.unmanageRole(store.RoleBindingSubjectUser, "username"))

	r.GET("/ui/v1/rbac/simple-groups", h.getSimpleGroups)
	r.GET("/ui/v1/rbac/groups", h.getGroups)
	r.POST("/ui/v1/rbac/groups", h.postGroup)
	r.GET("/ui/v1/rbac/groups/:slug", h.getGroup)
	r.GET("/ui/v1/rbac/groups/:slug/members", h.getGroupMembers)
	r.PATCH("/ui/v1/rbac/groups/:slug", h.patchGroup)
	r.DELETE("/ui/v1/rbac/groups/:slug", h.deleteGroup)
	r.POST("/ui/v1/rbac/groups/:slug/unmanage", h.postUnmanageGroup)
	r.POST("/ui/v1/rbac/groups/:slug/add-users", h.postGroupAddUsers)
	r.POST("/ui/v1/rbac/groups/:slug/remove-users", h.postGroupRemoveUsers)
	r.POST("/ui/v1/rbac/groups/:slug/grant-role", h.postGroupGrantRole)
	r.POST("/ui/v1/rbac/groups/:slug/revoke-role", h.postGroupRevokeRole)
	r.POST("/ui/v1/rbac/groups/:slug/unmanage-role", h.unmanageRole(store.RoleBindingSubjectGroup, "slug"))
	r.POST("/ui/v1/rbac/service-accounts/:slug/grant-role", h.postServiceAccountGrantRole)
	r.POST("/ui/v1/rbac/service-accounts/:slug/revoke-role", h.postServiceAccountRevokeRole)
	r.POST("/ui/v1/rbac/service-accounts/:slug/unmanage-role", h.unmanageRole(store.RoleBindingSubjectServiceAccount, "slug"))

	r.GET("/ui/v1/rbac/roles", h.getRoles)
	r.POST("/ui/v1/rbac/roles", h.postRole)
	r.GET("/ui/v1/rbac/roles/:kind/:slug", h.getRoleByKindSlug)
	r.PATCH("/ui/v1/rbac/roles/:kind/:slug", h.patchRole)
	r.DELETE("/ui/v1/rbac/roles/:kind/:slug", h.deleteRole)
	r.POST("/ui/v1/rbac/roles/:kind/:slug/unmanage", h.postUnmanageRole)
	r.GET("/ui/v1/rbac/role-permissions/:kind", h.getRolePermissions)
	r.GET("/ui/v1/rbac/grantable-roles", h.getGrantableGlobalRoles)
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

func failed(c *gin.Context, err error, notFound string) bool {
	if err == nil {
		return false
	}
	var cycle *rbacdomain.CycleError
	switch {
	case webresp.NotCovered(c, err):
	case errors.As(err, &cycle):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(cycle.Error()))
	case errors.Is(err, rolebinding.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("Grant does not exist"))
	case errors.Is(err, rbacdomain.ErrUserNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("user not found"))
	case errors.Is(err, rbacdomain.ErrGroupNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(notFound))
	case errors.Is(err, rbacdomain.ErrOIDCManagedGroup):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("the OIDC provider of this user sets who is in this group at every sign-in; change the group at the provider"))
	case errors.Is(err, rbacdomain.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden,
			response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, store.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(notFound))
	default:
		webresp.Internal(c, err)
	}
	return true
}

func bindJSON(c *gin.Context, out any) bool {
	if err := c.ShouldBindJSON(out); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return false
	}
	return true
}

func listQuery(c *gin.Context) (rbacdomain.ListQuery, bool) {
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return rbacdomain.ListQuery{}, false
	}
	return rbacdomain.ListQuery{Search: params.Search, Sort: params.Sort, Page: params.Page}, true
}

func listFailed(c *gin.Context, err error) bool {
	if err == nil {
		return false
	}
	if weblist.RespondInvalid(c, err) {
		return true
	}
	return failed(c, err, "not found")
}

func (h *Handler) getSimpleUsers(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	users, err := h.svc.ListSimpleUsers(c.Request.Context(), u, rbacdomain.SimpleUserQuery{ListQuery: q, Kind: c.Query("kind")})
	if listFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(users, toSimpleUserResponse)))
}

func (h *Handler) getUsers(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	users, err := h.svc.ListUsers(c.Request.Context(), u, rbacdomain.UserListQuery{ListQuery: q, ExcludeGroup: c.Query("exclude_group")})
	if listFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(users, toUserResponse)))
}

func (h *Handler) getUser(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	target, err := h.svc.GetUser(c.Request.Context(), u, c.Param("username"))
	if failed(c, err, "user not found") {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toUserResponse(target)))
}

type groupNameRequest struct {
	Name string `json:"name"`
}

type groupCreateRequest struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func (h *Handler) getSimpleGroups(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	groups, err := h.svc.ListSimpleGroups(c.Request.Context(), u, q)
	if listFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(groups, toSimpleGroupResponse)))
}

func (h *Handler) getGroups(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	groups, err := h.svc.ListGroups(c.Request.Context(), u, rbacdomain.GroupListQuery{ListQuery: q})
	if listFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(groups, toGroupListEntryResponse)))
}

func (h *Handler) getGroup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	g, err := h.svc.GetGroup(c.Request.Context(), u, c.Param("slug"))
	if failed(c, err, "group not found") {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toGroupResponse(g)))
}

func (h *Handler) getGroupMembers(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	members, err := h.svc.ListGroupMembers(c.Request.Context(), u, c.Param("slug"), q)
	if err != nil {
		if weblist.RespondInvalid(c, err) {
			return
		}
		failed(c, err, "group not found")
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(members, toGroupMemberResponse)))
}

func (h *Handler) postGroup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body groupCreateRequest
	if !bindJSON(c, &body) {
		return
	}
	g, fieldErrs, err := h.svc.CreateGroup(c.Request.Context(), u, rbacdomain.CreateGroupInput{Slug: body.Slug, Name: body.Name})
	if errors.Is(err, rbacdomain.ErrGroupSlugTaken) {
		fieldErrs, err = rbacdomain.FieldErrors{"slug": "slug already taken"}, nil
	}
	if failed(c, err, "group not found") {
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(newGroupResponse{Slug: g.Slug}).AddMessage("group created"))
}

func (h *Handler) patchGroup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body groupNameRequest
	if !bindJSON(c, &body) {
		return
	}
	_, fieldErrs, err := h.svc.UpdateGroupName(c.Request.Context(), u, c.Param("slug"), body.Name, "")
	if failed(c, err, "group not found") {
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("group updated"))
}

func (h *Handler) postUnmanageGroup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, _, err := h.svc.UpdateGroup(webresp.Unmanaging(c), u, c.Param("slug"), rbacdomain.UpdateGroupInput{ManagedBy: webresp.NoManager()})
	if failed(c, err, "group not found") {
		return
	}
	webresp.Unmanaged(c)
}

func (h *Handler) unmanageRole(kind store.RoleBindingSubject, param string) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := h.caller(c)
		if !ok {
			return
		}
		var body groupRoleRequest
		if !bindJSON(c, &body) {
			return
		}
		subject := rolebinding.Subject{Kind: string(kind), Name: c.Param(param)}
		if _, err := h.svc.SetGlobalRoleManager(webresp.Unmanaging(c), u, subject, body.Role, ""); failed(c, err, "Grant does not exist") {
			return
		}
		webresp.Unmanaged(c)
	}
}

func (h *Handler) deleteGroup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if failed(c, h.svc.DeleteGroup(c.Request.Context(), u, c.Param("slug"), ""), "group not found") {
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("group deleted"))
}

type groupUsersRequest struct {
	Usernames []string `json:"usernames"`
}

type groupRoleRequest struct {
	Role string `json:"role"`
}

func (h *Handler) postGroupAddUsers(c *gin.Context) {
	h.postGroupMembership(c, true)
}

func (h *Handler) postGroupRemoveUsers(c *gin.Context) {
	h.postGroupMembership(c, false)
}

func (h *Handler) postGroupMembership(c *gin.Context, add bool) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	slug := c.Param("slug")
	var body groupUsersRequest
	if !bindJSON(c, &body) {
		return
	}
	var err error
	if add {
		err = h.svc.AddUsersToGroup(c.Request.Context(), u, slug, body.Usernames)
	} else {
		err = h.svc.RemoveUsersFromGroup(c.Request.Context(), u, slug, body.Usernames)
	}
	if failed(c, err, "group not found") {
		return
	}
	msg := "users added to group"
	if !add {
		msg = "users removed from group"
	}
	c.JSON(http.StatusOK, response.New().AddMessage(msg))
}

type roleMutation func(ctx context.Context, caller model.Principal, role string) error

func (h *Handler) postGroupGrantRole(c *gin.Context) {
	h.postGroupRoleMutation(c, true, h.svc.GrantGlobalRoleToGroup)
}

func (h *Handler) postGroupRevokeRole(c *gin.Context) {
	h.postGroupRoleMutation(c, false, h.svc.RevokeGlobalRoleFromGroup)
}

func (h *Handler) postUserGrantRole(c *gin.Context) {
	h.postUserRoleMutation(c, true, h.svc.GrantGlobalRoleToUser)
}

func (h *Handler) postUserRevokeRole(c *gin.Context) {
	h.postUserRoleMutation(c, false, h.svc.RevokeGlobalRoleFromUser)
}

func (h *Handler) postServiceAccountGrantRole(c *gin.Context) {
	h.postServiceAccountRoleMutation(c, true)
}

func (h *Handler) postServiceAccountRevokeRole(c *gin.Context) {
	h.postServiceAccountRoleMutation(c, false)
}

func (h *Handler) postServiceAccountRoleMutation(c *gin.Context, grant bool) {
	subject := rolebinding.Subject{Kind: string(store.RoleBindingSubjectServiceAccount), Name: c.Param("slug")}
	h.postRoleMutation(c, "service account", grant, func(ctx context.Context, u model.Principal, role string) error {
		var errs rbacdomain.FieldErrors
		var err error
		if grant {
			_, _, errs, err = h.svc.GrantGlobalRole(ctx, u, subject, role, rolebinding.Options{})
		} else {
			errs, err = h.svc.RevokeGlobalRole(ctx, u, subject, role, rolebinding.Options{})
		}
		if err != nil {
			return err
		}
		if _, ok := errs["role"]; ok {
			return rbacdomain.ErrUnknownGlobalRole
		}
		if len(errs) > 0 {
			return rbacdomain.ErrUserNotFound
		}
		return nil
	})
}

func (h *Handler) postGroupRoleMutation(c *gin.Context, grant bool, mutate func(context.Context, model.Principal, string, string) error) {
	slug := c.Param("slug")
	h.postRoleMutation(c, "group", grant, func(ctx context.Context, u model.Principal, role string) error {
		return mutate(ctx, u, slug, role)
	})
}

func (h *Handler) postUserRoleMutation(c *gin.Context, grant bool, mutate func(context.Context, model.Principal, string, string) error) {
	username := c.Param("username")
	h.postRoleMutation(c, "user", grant, func(ctx context.Context, u model.Principal, role string) error {
		return mutate(ctx, u, username, role)
	})
}

func (h *Handler) postRoleMutation(c *gin.Context, subject string, grant bool, mutate roleMutation) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body groupRoleRequest
	if !bindJSON(c, &body) {
		return
	}
	err := mutate(c.Request.Context(), u, body.Role)
	if errors.Is(err, rbacdomain.ErrUnknownGlobalRole) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(
			fmt.Sprintf("Unknown global role: %s", body.Role)))
		return
	}
	if failed(c, err, subject+" not found") {
		return
	}
	msg := "Role has been granted"
	if !grant {
		msg = "Role has been revoked"
	}
	c.JSON(http.StatusOK, response.New().AddMessage(msg))
}

func (h *Handler) getGrantableGlobalRoles(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	roles, err := h.svc.GrantableGlobalRoles(c.Request.Context(), u)
	if failed(c, err, "not found") {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(grantable.From(roles)))
}

func (h *Handler) getRoles(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	q, ok := listQuery(c)
	if !ok {
		return
	}
	roles, err := h.svc.ListRolesPage(c.Request.Context(), u, rbacdomain.RoleListQuery{ListQuery: q, Kind: c.Query("kind")})
	if listFailed(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(roles, toRoleResponse)))
}

func (h *Handler) getRoleByKindSlug(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	kind := c.Param("kind")
	slug := c.Param("slug")
	role, err := h.svc.GetRole(c.Request.Context(), u, kind, slug)
	if errors.Is(err, rbacdomain.ErrRoleNotFound) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(
			fmt.Sprintf("role of type %s and slug %s does not exist", kind, slug)))
		return
	}
	if failed(c, err, "role not found") {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toRoleResponse(role)))
}
