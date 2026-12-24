package services

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/model"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const maxRequestBodyBytes = 64 * 1024

type Handler struct {
	svc servicesdomain.Service
}

func NewHandler(svc servicesdomain.Service) *Handler {
	return &Handler{svc: svc}
}

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.POST("/ui/v1/services/test-connection/:kind", h.postTestConnection)
	r.POST("/ui/v1/services/get-source-schema/:kind", h.postGetSourceSchema)
	r.POST("/ui/v1/services/preview-namespaces/:kind", h.postPreviewNamespaces)
	h.registerBrowse(r)
}

func (h *Handler) postTestConnection(c *gin.Context) {
	caller, body, ok := h.prepare(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.svc.TestConnection(c.Request.Context(), caller, c.Param("kind"), json.RawMessage(body))
	h.write(c, data, fieldErrs, err)
}

func (h *Handler) postGetSourceSchema(c *gin.Context) {
	caller, body, ok := h.prepare(c)
	if !ok {
		return
	}
	in, err := schemaInputFrom(body)
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	data, fieldErrs, err := h.svc.GetSchema(c.Request.Context(), caller, c.Param("kind"), in)
	h.write(c, data, fieldErrs, err)
}

func (h *Handler) postPreviewNamespaces(c *gin.Context) {
	caller, body, ok := h.prepare(c)
	if !ok {
		return
	}
	var req namespacePreviewRequest
	if err := json.Unmarshal(body, &req); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	data, fieldErrs, err := h.svc.PreviewNamespaces(c.Request.Context(), caller, c.Param("kind"),
		servicesdomain.NamespacePreviewInput{Connection: req.Connection, Data: req.Data})
	h.write(c, data, fieldErrs, err)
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

func (h *Handler) prepare(c *gin.Context) (model.Principal, []byte, bool) {
	caller, ok := h.caller(c)
	if !ok {
		return model.Principal{}, nil, false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxRequestBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("request body too large or unreadable"))
		return model.Principal{}, nil, false
	}
	return caller, body, true
}

func (h *Handler) write(c *gin.Context, data any, fieldErrs map[string]string, err error) {
	if err != nil {
		switch {
		case errors.Is(err, servicesdomain.ErrUnsupportedKind):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(
				"Unsupported source kind: "+c.Param("kind")))
		case errors.Is(err, servicesdomain.ErrConnectionNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
		case errors.Is(err, servicesdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		default:
			var dsErr *servicesdomain.DataSourceError
			if errors.As(err, &dsErr) {
				c.JSON(http.StatusOK, response.New().MarkFailedMessage(dsErr.Error()))
				return
			}
			webresp.Internal(c, err)
		}
		return
	}
	if len(fieldErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fieldErrs, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(data))
}
