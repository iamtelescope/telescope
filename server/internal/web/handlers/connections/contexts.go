package connections

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/model"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

func (h *Handler) postContexts(c *gin.Context) {
	u, _, target, ok := h.contextTarget(c)
	if !ok {
		return
	}
	data, fieldErrs, err := h.tester.ListContexts(c.Request.Context(), u, target)
	writeTest(c, data, fieldErrs, err)
}

func (h *Handler) postTestContext(c *gin.Context) {
	u, name, target, ok := h.contextTarget(c)
	if !ok {
		return
	}
	if name == "" {
		c.JSON(http.StatusOK, response.New().MarkInvalid(map[string]string{"context": "This field is required."}, nil))
		return
	}
	data, fieldErrs, err := h.tester.TestContext(c.Request.Context(), u, target, name)
	writeTest(c, data, fieldErrs, err)
}

func (h *Handler) contextTarget(c *gin.Context) (model.Principal, string, servicesdomain.ContextTarget, bool) {
	u, ok := h.caller(c)
	if !ok {
		return model.Principal{}, "", servicesdomain.ContextTarget{}, false
	}
	target := servicesdomain.ContextTarget{Connection: c.Param("slug"), Kind: c.Param("kind")}
	req, overrides, ok := h.testInput(c, u, target.Connection, target.Kind)
	target.Overrides = overrides
	return u, req.Context, target, ok
}

func (h *Handler) testInput(c *gin.Context, u model.Principal, slug, kind string) (connectionTestRequest, servicesdomain.ConnectionOverrides, bool) {
	var req connectionTestRequest
	var overrides servicesdomain.ConnectionOverrides
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTestBodyBytes)
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("request body too large or unreadable"))
		return req, overrides, false
	}
	if len(bytes.TrimSpace(body)) > 0 {
		if err := json.Unmarshal(body, &req); err != nil {
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
			return req, overrides, false
		}
	}
	if dataPresent(req.Data) {
		if slug != "" {
			conn, err := h.svc.Get(c.Request.Context(), u, slug)
			if err != nil {
				if errors.Is(err, connsdomain.ErrNotFound) {
					c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
					return req, overrides, false
				}
				webresp.Internal(c, err)
				return req, overrides, false
			}
			kind = conn.Kind
		}
		data, formatErrs := decodeData(kind, req.Data)
		if len(formatErrs) > 0 {
			c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
			return req, overrides, false
		}
		overrides.Data = data
	}
	secrets, formatErrs := parseSecretInput(req.Secrets)
	if len(formatErrs) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(formatErrs, nil))
		return req, overrides, false
	}
	overrides.Secrets = secrets
	return req, overrides, true
}

func writeTest(c *gin.Context, data any, fieldErrs map[string]string, err error) {
	if err != nil {
		switch {
		case errors.Is(err, servicesdomain.ErrConnectionNotFound):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage(connsdomain.NotFoundMessage))
		case errors.Is(err, servicesdomain.ErrInsufficientPermissions):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("insufficient permissions"))
		case errors.Is(err, servicesdomain.ErrUnsupportedKind):
			c.JSON(http.StatusOK, response.New().MarkFailedMessage("unsupported connection kind"))
		default:
			var dsErr *servicesdomain.DataSourceError
			if errors.As(err, &dsErr) {
				_ = c.Error(err)
				c.JSON(http.StatusOK, response.New().MarkFailedMessage("connection test failed"))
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
