package mcpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	"github.com/iamtelescope/telescope/internal/domain/model"
)

const (
	Path            = "/mcp"
	ProtocolVersion = "2026-07-28"
	MaxBodyBytes    = 1 << 20

	protocolVersionHeader = "MCP-Protocol-Version"
	bearerScheme          = "Bearer "
)

var ErrInvalidToken = errors.New("mcpapi: invalid token")

type Authenticate func(ctx context.Context, token string) (context.Context, error)

type Access interface {
	IsMCPAllowed(ctx context.Context, u model.Principal) (bool, error)
}

type Limiter interface {
	AcquireSystem(ctx context.Context, u model.Principal, op guardrailsdomain.SystemOperation) error
}

type Options struct {
	Enabled             bool
	AuthenticateKey     Authenticate
	AuthenticateOAuth   Authenticate
	ResourceMetadataURL string
	Access              Access
	Limiter             Limiter
	AllowedOrigins      []string
	Tools               []Tool
	ToolTimeout         time.Duration
	PrepareTools        func(ctx context.Context, caller model.Principal) (context.Context, error)
	MaxResponseBytes    int
	Version             string
	Logger              *slog.Logger
}

type Handler struct {
	enabled          bool
	key              Authenticate
	oauth            Authenticate
	resourceMetadata string
	access           Access
	limiter          Limiter
	origins          map[string]struct{}
	logger           *slog.Logger
	server           *mcp.Server
	next             http.Handler
}

func NewHandler(o Options) *Handler {
	h := &Handler{
		enabled:          o.Enabled,
		key:              o.AuthenticateKey,
		oauth:            o.AuthenticateOAuth,
		resourceMetadata: o.ResourceMetadataURL,
		access:           o.Access,
		limiter:          o.Limiter,
		origins:          map[string]struct{}{},
		logger:           o.Logger,
	}
	for _, origin := range o.AllowedOrigins {
		h.origins[strings.ToLower(origin)] = struct{}{}
	}
	if o.Enabled {
		h.server = newServer(o.Version, o.Logger)
		newRegistry(h.server, o)
		h.next = newTransport(h.server, o.Logger)
	}
	return h
}

func (h *Handler) RegisterRoutes(gin.IRouter) {}

func (h *Handler) RegisterPublicRoutes(r gin.IRouter) {
	r.Any(Path, func(c *gin.Context) {
		h.ServeHTTP(c.Writer, c.Request)
	})
}

func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !h.enabled {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		h.refuse(w, r, http.StatusMethodNotAllowed, outcomeMethod, "method not allowed")
		return
	}
	if !h.originAllowed(r) {
		h.refuse(w, r, http.StatusForbidden, outcomeOrigin, "origin not allowed")
		return
	}
	if requested := r.Header.Get(protocolVersionHeader); requested != ProtocolVersion {
		h.refuseVersion(w, r, requested)
		return
	}
	ctx, caller, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	allowed, err := h.access.IsMCPAllowed(ctx, caller)
	if err != nil {
		h.fail(w, r, "mcp access check failed", err)
		return
	}
	if !allowed {
		h.refuse(w, r, http.StatusForbidden, outcomeForbidden, "MCP is not available to this account")
		return
	}
	if err := h.limiter.AcquireSystem(ctx, caller, guardrailsdomain.SystemOperationMCP); err != nil {
		var quota *guardrailsdomain.QuotaError
		if !errors.As(err, &quota) {
			h.fail(w, r, "mcp system guardrail check failed", err)
			return
		}
		w.Header().Set("Retry-After", retryAfterSeconds(quota.RetryAfter))
		h.refuse(w, r, http.StatusTooManyRequests, outcomeRateLimited, quota.Error())
		return
	}
	meta := audit.MetaFrom(ctx)
	meta.Via = audit.ViaMCP
	ctx = audit.WithMeta(ctx, meta)
	countRequest(outcomeServed)
	h.next.ServeHTTP(&noStore{ResponseWriter: w}, r.WithContext(ctx))
}

type noStore struct {
	http.ResponseWriter
	sent bool
}

func (n *noStore) Unwrap() http.ResponseWriter { return n.ResponseWriter }

func (n *noStore) WriteHeader(status int) {
	if !n.sent {
		n.sent = true
		n.Header().Set("Cache-Control", "no-store")
	}
	n.ResponseWriter.WriteHeader(status)
}

func (n *noStore) Write(p []byte) (int, error) {
	if !n.sent {
		n.WriteHeader(http.StatusOK)
	}
	return n.ResponseWriter.Write(p)
}

func (n *noStore) Flush() {
	if f, ok := n.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (h *Handler) originAllowed(r *http.Request) bool {
	values := r.Header.Values("Origin")
	if len(values) == 0 {
		return true
	}
	if len(values) > 1 {
		return false
	}
	_, ok := h.origins[strings.ToLower(values[0])]
	return ok
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (context.Context, model.Principal, bool) {
	ctx := common.WithUserInfo(r.Context(), nil)
	token, reason := bearerToken(r)
	if reason != "" {
		h.unauthorized(w, r, false, reason)
		return ctx, model.Principal{}, false
	}
	check := h.key
	if common.IsOAuthAccessTokenFormat(token) {
		check = h.oauth
	}
	if check == nil {
		h.unauthorized(w, r, true, "OAuth is off")
		return ctx, model.Principal{}, false
	}
	authed, err := check(ctx, token)
	if err != nil {
		if errors.Is(err, ErrInvalidToken) {
			h.unauthorized(w, r, true, err.Error())
		} else {
			h.fail(w, r, "mcp token check failed", err)
		}
		return ctx, model.Principal{}, false
	}
	info, ok := common.UserInfoFromContext(authed)
	if !ok || info == nil {
		h.fail(w, r, "mcp token check failed", errors.New("no caller after authentication"))
		return ctx, model.Principal{}, false
	}
	return authed, model.PrincipalFrom(info), true
}

func bearerToken(r *http.Request) (string, string) {
	values := r.Header.Values("Authorization")
	switch {
	case len(values) == 0:
		return "", "no authorization header"
	case len(values) > 1:
		return "", "more than one authorization header"
	}
	raw := values[0]
	if len(raw) < len(bearerScheme) || !strings.EqualFold(raw[:len(bearerScheme)], bearerScheme) {
		return "", "authorization scheme is not Bearer"
	}
	token := strings.TrimSpace(raw[len(bearerScheme):])
	if token == "" {
		return "", "empty bearer token"
	}
	return token, ""
}

func (h *Handler) unauthorized(w http.ResponseWriter, r *http.Request, shown bool, reason string) {
	challenge := "Bearer"
	sep := " "
	if shown {
		challenge += sep + `error="invalid_token"`
		sep = ", "
	}
	if h.resourceMetadata != "" {
		challenge += sep + fmt.Sprintf("resource_metadata=%q", h.resourceMetadata)
	}
	w.Header().Set("WWW-Authenticate", challenge)
	h.logger.LogAttrs(r.Context(), slog.LevelInfo, "mcp authentication refused", slog.String("reason", reason))
	h.refuse(w, r, http.StatusUnauthorized, outcomeUnauthenticated, "authentication required")
}

func (h *Handler) refuse(w http.ResponseWriter, _ *http.Request, status int, outcome, message string) {
	countRequest(outcome)
	http.Error(w, message, status)
}

func (h *Handler) fail(w http.ResponseWriter, r *http.Request, what string, err error) {
	h.logger.LogAttrs(r.Context(), slog.LevelError, what, slog.String("error", err.Error()))
	h.refuse(w, r, http.StatusInternalServerError, outcomeError, "internal error")
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string   `json:"jsonrpc"`
	ID      any      `json:"id"`
	Error   rpcError `json:"error"`
}

func (h *Handler) refuseVersion(w http.ResponseWriter, _ *http.Request, requested string) {
	countRequest(outcomeProtocol)
	message := fmt.Sprintf("protocol version %q is not supported by this server", requested)
	if requested == "" {
		message = protocolVersionHeader + " header is required"
	}
	body, _ := json.Marshal(rpcResponse{
		JSONRPC: "2.0",
		Error: rpcError{
			Code:    mcp.CodeUnsupportedProtocolVersion,
			Message: message,
			Data:    mcp.UnsupportedProtocolVersionData{Supported: []string{ProtocolVersion}, Requested: requested},
		},
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write(body)
}

func retryAfterSeconds(d time.Duration) string {
	return strconv.Itoa(max(int(math.Ceil(d.Seconds())), 1))
}
