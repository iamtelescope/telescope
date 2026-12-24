package settings

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const maxBodyBytes = 16 * 1024

type Handler struct {
	svc settingsdomain.Service
}

func NewHandler(svc settingsdomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/system-settings", h.get)
	r.PATCH("/ui/v1/system-settings", h.patch)
	r.POST("/ui/v1/system-settings/unmanage", h.unmanage)
}

type settingsJSON struct {
	MCPAccess  string     `json:"mcp_access"`
	UpdateTime *time.Time `json:"update_time,omitempty"`
	Manager    string     `json:"manager,omitempty"`
}

func out(s settingsdomain.Settings) settingsJSON {
	res := settingsJSON{MCPAccess: string(s.MCPAccess), Manager: managed.Initial(s.ManagedBy)}
	if !s.UpdateTime.IsZero() {
		t := s.UpdateTime
		res.UpdateTime = &t
	}
	return res
}

func (h *Handler) caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func (h *Handler) fail(c *gin.Context, err error) {
	if errors.Is(err, settingsdomain.ErrInsufficientPermissions) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		return
	}
	webresp.Internal(c, err)
}

func (h *Handler) get(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	s, err := h.svc.Get(c.Request.Context(), u)
	if err != nil {
		h.fail(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(out(s)))
}

func (h *Handler) patch(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(c.Request.Body, maxBodyBytes))
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("cannot read request body"))
		return
	}
	var body settingsJSON
	if err := json.Unmarshal(raw, &body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body: "+err.Error()))
		return
	}
	s, fieldErrs, err := h.svc.Update(c.Request.Context(), u, settingsdomain.Settings{MCPAccess: settingsdomain.MCPAccess(body.MCPAccess)}, nil)
	if err != nil {
		h.fail(c, err)
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(out(s)))
}

func (h *Handler) unmanage(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if _, _, err := h.svc.Update(webresp.Unmanaging(c), u, settingsdomain.Settings{ManagedBy: webresp.NoManager()}, []string{managed.Field}); err != nil {
		h.fail(c, err)
		return
	}
	webresp.Unmanaged(c)
}
