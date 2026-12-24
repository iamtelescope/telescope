package rbac

import (
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

type roleCreateRequest struct {
	Kind        string   `json:"kind"`
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Permissions []string `json:"permissions"`
}

type rolePatchRequest struct {
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Permissions *[]string `json:"permissions"`
}

type choiceResponse struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Operations  []string `json:"operations"`
	Needs       string   `json:"needs"`
	Allowed     bool     `json:"allowed"`
}

type editableResponse struct {
	Type        string           `json:"type"`
	Grant       choiceResponse   `json:"grant"`
	Permissions []choiceResponse `json:"permissions"`
}

func customRoleResponse(r rolesdomain.Role) roleResponse {
	return roleResponse{
		Slug:         r.Slug,
		Name:         r.Name,
		Description:  r.Description,
		Type:         r.Kind,
		Permissions:  orEmpty(r.Permissions),
		BindingCount: r.BindingCount,
		CreatedAt:    timeOrNil(r.CreatedAt),
		UpdatedAt:    timeOrNil(r.UpdatedAt),
		Manager:      r.ManagedBy,
	}
}

func timeOrNil(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func roleFailed(c *gin.Context, err error) bool {
	switch {
	case err == nil:
		return false
	case webresp.NotCovered(c, err):
	case errors.Is(err, rolesdomain.ErrForbidden):
		c.AbortWithStatusJSON(http.StatusForbidden, response.New().MarkFailedMessage("insufficient permissions"))
	case errors.Is(err, rolesdomain.ErrNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("role not found"))
	case errors.Is(err, rolesdomain.ErrBuiltin):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("a built-in role cannot be changed or deleted"))
	case errors.Is(err, rolesdomain.ErrLimitReached):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("this kind already has the most custom roles the server allows"))
	default:
		webresp.Internal(c, err)
	}
	return true
}

func (h *Handler) postRole(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body roleCreateRequest
	if !bindJSON(c, &body) {
		return
	}
	created, fieldErrs, err := h.roles.Create(c.Request.Context(), u, rolesdomain.CreateInput{
		Kind: body.Kind, Slug: body.Slug, Name: body.Name, Description: body.Description, Permissions: body.Permissions,
	})
	if roleFailed(c, err) {
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("role created").WithData(customRoleResponse(created)))
}

func (h *Handler) patchRole(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body rolePatchRequest
	if !bindJSON(c, &body) {
		return
	}
	updated, fieldErrs, err := h.roles.Update(c.Request.Context(), u, c.Param("kind"), c.Param("slug"), rolesdomain.UpdateInput{
		Name: body.Name, Description: body.Description, Permissions: body.Permissions,
	})
	if roleFailed(c, err) {
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("role updated").WithData(customRoleResponse(updated)))
}

func (h *Handler) postUnmanageRole(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, _, err := h.roles.Update(webresp.Unmanaging(c), u, c.Param("kind"), c.Param("slug"), rolesdomain.UpdateInput{ManagedBy: webresp.NoManager()})
	if roleFailed(c, err) {
		return
	}
	webresp.Unmanaged(c)
}

func (h *Handler) deleteRole(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if roleFailed(c, h.roles.Delete(c.Request.Context(), u, c.Param("kind"), c.Param("slug"), "")) {
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("role deleted"))
}

func (h *Handler) getRolePermissions(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	e, err := h.roles.Editable(c.Request.Context(), u, c.Param("kind"))
	if roleFailed(c, err) {
		return
	}
	out := editableResponse{
		Type:        e.Kind,
		Grant:       choiceResponse{Name: e.Grant.Name, Operations: []string{}, Needs: e.Grant.Needs, Allowed: e.Grant.Allowed},
		Permissions: make([]choiceResponse, 0, len(e.Permissions)),
	}
	for _, p := range e.Permissions {
		out.Permissions = append(out.Permissions, choiceResponse{
			Name: p.Name, Description: p.Description, Operations: orEmpty(p.Operations), Needs: p.Needs, Allowed: p.Allowed,
		})
	}
	c.JSON(http.StatusOK, response.New().WithData(out))
}
