package guardrails

import (
	"net/http"

	"github.com/gin-gonic/gin"

	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

var onlyManager = []string{managed.Field}

func (h *Handler) unmanaged(c *gin.Context, fieldErrs guardrailsdomain.FieldErrors, err error) {
	switch {
	case err != nil:
		h.fail(c, err)
	case len(fieldErrs) > 0:
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
	default:
		webresp.Unmanaged(c)
	}
}

func (h *Handler) unmanage(kind guardrailsdomain.ResourceKind) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := h.caller(c)
		if !ok {
			return
		}
		_, fieldErrs, err := h.svc.Update(webresp.Unmanaging(c), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")},
			guardrailsdomain.Limits{ManagedBy: webresp.NoManager()}, onlyManager)
		h.unmanaged(c, fieldErrs, err)
	}
}

func (h *Handler) unmanageOverride(kind guardrailsdomain.ResourceKind) gin.HandlerFunc {
	return func(c *gin.Context) {
		u, ok := h.caller(c)
		if !ok {
			return
		}
		_, fieldErrs, err := h.svc.UpdateOverride(webresp.Unmanaging(c), u, guardrailsdomain.Resource{Kind: kind, Name: c.Param("slug")},
			pathSubject(c), guardrailsdomain.OverrideLimits{ManagedBy: webresp.NoManager()}, onlyManager)
		h.unmanaged(c, fieldErrs, err)
	}
}

func (h *Handler) unmanageSystem(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, fieldErrs, err := h.svc.UpdateSystem(webresp.Unmanaging(c), u, guardrailsdomain.SystemLimits{ManagedBy: webresp.NoManager()}, onlyManager)
	h.unmanaged(c, fieldErrs, err)
}

func (h *Handler) unmanageSystemOverride(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	_, fieldErrs, err := h.svc.UpdateSystemOverride(webresp.Unmanaging(c), u, systemPathSubject(c),
		guardrailsdomain.SystemOverrideLimits{ManagedBy: webresp.NoManager()}, onlyManager)
	h.unmanaged(c, fieldErrs, err)
}
