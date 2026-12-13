package auth

import (
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"
)

const (
	reasonUnknownUser    = "unknown_user"
	reasonInactiveUser   = "inactive_user"
	reasonNotAllowed     = "local_login_not_allowed"
	reasonBadPassword    = "bad_password"
	reasonBadInviteCode  = "bad_invite_code"
	reasonMalformedInput = "malformed_input"
	reasonLookupFailed   = "lookup_failed"

	reasonCredentialsChanged = "credentials_changed"

	reasonRateLimited        = "rate_limited"
	reasonLimiterUnavailable = "limiter_unavailable"
)

var errCredentialsChanged = errors.New("auth: credentials changed during sign-in")

// A credential was presented and rejected: it counts against the throttle and
// it is logged. Kept as one call so the two can never drift apart -- a new
// rejection branch that only logged would hand its attempt back.
//
// Deliberately not used for malformed input or an internal lookup error:
// neither spent any password work, and an outage should not throttle the
// people waiting it out.
func (h *Handler) rejectCredential(c *gin.Context, username, reason string) {
	chargeAttempt(c)
	h.logAuthFailure(c, username, "", reason)
}

func (h *Handler) logAuthFailure(c *gin.Context, username, addr, reason string, extra ...slog.Attr) {
	countLocalFailure(reason)
	if addr == "" {
		addr = c.ClientIP()
	}
	attrs := []slog.Attr{
		slog.String("event", "login_failed"),
		slog.String("username", username),
		slog.String("reason", reason),
		slog.String("path", c.FullPath()),
	}
	attrs = h.withAddr(attrs, addr)
	h.logger.LogAttrs(c.Request.Context(), slog.LevelWarn, "auth: login failed",
		append(attrs, extra...)...)
}

func (h *Handler) logAuthSuccess(c *gin.Context, userID int64, username string) {
	countLocalSuccess()
	attrs := []slog.Attr{
		slog.String("event", "login_succeeded"),
		slog.Int64("user_id", userID),
		slog.String("username", username),
		slog.String("path", c.FullPath()),
	}
	h.logger.LogAttrs(c.Request.Context(), slog.LevelInfo, "auth: login succeeded", h.withAddr(attrs, c.ClientIP())...)
}

func (h *Handler) withAddr(attrs []slog.Attr, addr string) []slog.Attr {
	if shown := h.audit.Privacy().IP(addr); shown != "" {
		attrs = append(attrs, slog.String("remote_addr", shown))
	}
	return attrs
}
