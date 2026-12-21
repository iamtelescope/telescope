package oauth

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const deviceCodeUnknown = "This code is unknown, already used or expired. Start the sign-in again in telescopectl."

type deviceLookupRequest struct {
	UserCode string `json:"user_code"`
}

type deviceConsentResponse struct {
	consentResponse
	ClientAddr    string    `json:"client_addr"`
	RequestedAt   time.Time `json:"requested_at"`
	MaxTTLSeconds int64     `json:"max_ttl_seconds"`
}

func (h *Handler) deviceAuthorization(c *gin.Context) {
	noStore(c)
	if !h.svc.DeviceFlow() {
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	if !h.admit(c, DeviceAuthorizationRule, endpointDeviceAuthorization) {
		return
	}
	form, ok := h.form(c)
	if !ok {
		return
	}
	out, err := h.svc.DeviceAuthorize(c.Request.Context(), oauthdomain.DeviceAuthorizationInput{
		ClientID:   form.Get("client_id"),
		Scope:      form.Get("scope"),
		Resource:   form.Get("resource"),
		GrantName:  form.Get(GrantNameParam),
		OnlySet:    form.Get(GrantSetParam),
		ClientAddr: c.ClientIP(),
	})
	var refused *oauthdomain.Error
	switch {
	case errors.As(err, &refused):
		count(endpointDeviceAuthorization, outcomeRefused)
		c.JSON(http.StatusBadRequest, gin.H{"error": refused.Code, "error_description": refused.Description})
	case errors.Is(err, oauthdomain.ErrDeviceFlowOff):
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	case err != nil:
		count(endpointDeviceAuthorization, outcomeError)
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: device authorization failed", slog.String("error", err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
	default:
		count(endpointDeviceAuthorization, outcomeOK)
		c.JSON(http.StatusOK, gin.H{
			"device_code":      out.DeviceCode,
			"user_code":        out.UserCode,
			"verification_uri": h.issuer + DevicePath,
			"expires_in":       int(out.ExpiresIn.Seconds()),
			"interval":         out.Interval,
		})
	}
}

func (h *Handler) postDeviceLookup(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	if !h.svc.DeviceFlow() {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("The sign-in with a code is off on this server."))
		return
	}
	ctx := c.Request.Context()
	byUser, err := h.throttle.TakeUser(ctx, DeviceLookupUserRule, u.Username)
	if err != nil {
		webresp.Internal(c, err)
		return
	}
	byAddr, err := h.throttle.TakeAddr(ctx, DeviceLookupAddrRule, c.ClientIP())
	if err != nil {
		webresp.Internal(c, err)
		return
	}
	if !byUser || !byAddr {
		count(endpointDeviceLookup, outcomeThrottled)
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("Too many codes were tried. Wait 15 minutes and try again."))
		return
	}
	var body deviceLookupRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	consent, err := h.svc.DeviceLookup(ctx, u, body.UserCode)
	switch {
	case errors.Is(err, oauthdomain.ErrRequestNotFound):
		count(endpointDeviceLookup, outcomeRefused)
		c.JSON(http.StatusOK, response.New().MarkInvalid(map[string]string{"user_code": deviceCodeUnknown}, nil))
	case err != nil:
		count(endpointDeviceLookup, outcomeError)
		webresp.Internal(c, err)
	default:
		count(endpointDeviceLookup, outcomeOK)
		c.JSON(http.StatusOK, response.New().WithData(deviceConsentResponse{
			consentResponse: toConsentResponse(consent.Consent),
			ClientAddr:      consent.ClientAddr,
			RequestedAt:     consent.RequestedAt.UTC(),
			MaxTTLSeconds:   int64(consent.MaxTTL.Seconds()),
		}))
	}
}

func (h *Handler) postDeviceApprove(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body approveRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	fields, err := h.svc.DeviceApprove(c.Request.Context(), u, c.Param("id"), grantOf(body))
	h.deviceDecided(c, endpointDeviceApprove, fields, err)
}

func (h *Handler) postDeviceDeny(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	err := h.svc.DeviceDeny(c.Request.Context(), u, c.Param("id"))
	h.deviceDecided(c, endpointDeviceDeny, nil, err)
}

func (h *Handler) deviceDecided(c *gin.Context, endpoint string, fields oauthdomain.FieldErrors, err error) {
	switch {
	case errors.Is(err, oauthdomain.ErrRequestNotFound):
		count(endpoint, outcomeRefused)
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(deviceCodeUnknown))
	case err != nil:
		count(endpoint, outcomeError)
		webresp.Internal(c, err)
	case len(fields) > 0:
		count(endpoint, outcomeRefused)
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
	default:
		count(endpoint, outcomeOK)
		c.JSON(http.StatusOK, response.New())
	}
}
