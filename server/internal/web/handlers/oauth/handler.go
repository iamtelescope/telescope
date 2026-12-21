package oauth

import (
	"errors"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
)

const (
	AuthorizePath = "/oauth/authorize"
	TokenPath     = "/oauth/token"
	RevokePath    = "/oauth/revoke"
	ConsentPath   = "/oauth/consent"

	DeviceAuthorizationPath = "/oauth/device_authorization"
	DevicePath              = "/oauth/device"

	AuthorizationServerMetadataPath = "/.well-known/oauth-authorization-server"
	OpenIDConfigurationPath         = "/.well-known/openid-configuration"
	ProtectedResourceMetadataPath   = "/.well-known/oauth-protected-resource"

	GrantNameParam = "telescope_grant_name"
	GrantSetParam  = "telescope_grant_set"

	grantAuthorizationCode = "authorization_code"
	grantRefreshToken      = "refresh_token"
)

var (
	TokenRule     = auth.ThrottleRule{Name: "oauth_token", Max: 300, Window: 15 * time.Minute}
	RevokeRule    = auth.ThrottleRule{Name: "oauth_revoke", Max: 300, Window: 15 * time.Minute}
	AuthorizeRule = auth.ThrottleRule{Name: "oauth_authorize", Max: 100, Window: 15 * time.Minute}

	DeviceAuthorizationRule = auth.ThrottleRule{Name: "oauth_device_authorization", Max: 30, Window: 15 * time.Minute}
	DeviceLookupUserRule    = auth.ThrottleRule{Name: "oauth_device_lookup_user", Max: 20, Window: 15 * time.Minute}
	DeviceLookupAddrRule    = auth.ThrottleRule{Name: "oauth_device_lookup_addr", Max: 50, Window: 15 * time.Minute}
)

type Options struct {
	Service      oauthdomain.Service
	Throttle     *auth.Throttle
	Issuer       string
	Resource     string
	GRPCResource string
	GRPCURL      string
	BasePath     string
	Logger       *slog.Logger

	ClientDocuments bool
}

type Handler struct {
	svc             oauthdomain.Service
	throttle        *auth.Throttle
	issuer          string
	resource        string
	grpcResource    string
	grpcURL         string
	basePath        string
	logger          *slog.Logger
	clientDocuments bool
}

func NewHandler(o Options) *Handler {
	return &Handler{
		svc:      o.Service,
		throttle: o.Throttle,
		issuer:   o.Issuer,
		resource: o.Resource,
		basePath: o.BasePath,

		grpcResource: o.GRPCResource,
		grpcURL:      o.GRPCURL,
		logger:       o.Logger,

		clientDocuments: o.ClientDocuments,
	}
}

func (h *Handler) enabled() bool { return h != nil && h.svc != nil }

func (h *Handler) RegisterRoutes(r gin.IRouter) {
	r.GET("/ui/v1/oauth/requests/:id", h.getRequest)
	r.POST("/ui/v1/oauth/requests/:id/approve", h.postApprove)
	r.POST("/ui/v1/oauth/requests/:id/deny", h.postDeny)
	r.GET("/ui/v1/oauth/connections", h.getConnections)
	r.GET("/ui/v1/oauth/connections/:slug", h.getConnection)
	r.PATCH("/ui/v1/oauth/connections/:slug", h.patchConnection)
	r.DELETE("/ui/v1/oauth/connections/:slug", h.deleteConnection)
	r.POST("/ui/v1/oauth/device/lookup", h.postDeviceLookup)
	r.POST("/ui/v1/oauth/device/:id/approve", h.postDeviceApprove)
	r.POST("/ui/v1/oauth/device/:id/deny", h.postDeviceDeny)
}

func (h *Handler) RegisterPublicRoutes(r gin.IRouter) {
	r.Use(noFraming)
	r.GET(AuthorizationServerMetadataPath, h.gate, h.serverMetadata)
	r.GET(AuthorizationServerMetadataPath+"/*rest", h.gate, h.serverMetadata)
	r.GET(OpenIDConfigurationPath, h.gate, h.serverMetadata)
	r.GET(ProtectedResourceMetadataPath, h.gate, h.resourceMetadata)
	r.GET(ProtectedResourceMetadataPath+"/*rest", h.gate, h.resourceMetadata)
	r.GET(AuthorizePath, h.gate, h.authorize)
	r.POST(TokenPath, h.gate, h.token)
	r.POST(RevokePath, h.gate, h.revoke)
	r.POST(DeviceAuthorizationPath, h.gate, h.deviceAuthorization)
}

func (h *Handler) gate(c *gin.Context) {
	if !h.enabled() {
		c.AbortWithStatusJSON(http.StatusNotFound, gin.H{"error": "not_found"})
		return
	}
	c.Next()
}

func (h *Handler) serverMetadata(c *gin.Context) {
	c.Header("Cache-Control", "public, max-age=300")
	grants := []string{grantAuthorizationCode, grantRefreshToken}
	meta := gin.H{
		"issuer":                                         h.issuer,
		"authorization_endpoint":                         h.issuer + AuthorizePath,
		"token_endpoint":                                 h.issuer + TokenPath,
		"revocation_endpoint":                            h.issuer + RevokePath,
		"response_types_supported":                       []string{"code"},
		"response_modes_supported":                       []string{"query"},
		"grant_types_supported":                          grants,
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"revocation_endpoint_auth_methods_supported":     []string{"none"},
		"scopes_supported":                               []string{oauthdomain.Scope},
		"authorization_response_iss_parameter_supported": true,
		"client_id_metadata_document_supported":          h.clientDocuments,
	}
	if h.svc.DeviceFlow() {
		meta["device_authorization_endpoint"] = h.issuer + DeviceAuthorizationPath
		meta["grant_types_supported"] = append(grants, oauthdomain.DeviceGrantType)
	}
	c.JSON(http.StatusOK, meta)
}

func (h *Handler) resourceMetadata(c *gin.Context) {
	rest := c.Param("rest")
	switch {
	case rest == "" || rest == "/" || h.names(h.resource, rest):
		c.Header("Cache-Control", "public, max-age=300")
		c.JSON(http.StatusOK, gin.H{
			"resource":                 h.resource,
			"authorization_servers":    []string{h.issuer},
			"scopes_supported":         []string{oauthdomain.Scope},
			"bearer_methods_supported": []string{"header"},
		})
	case h.grpcResource != "" && h.names(h.grpcResource, rest):
		c.Header("Cache-Control", "public, max-age=300")
		c.JSON(http.StatusOK, gin.H{
			"resource":                 h.grpcResource,
			"authorization_servers":    []string{h.issuer},
			"scopes_supported":         []string{oauthdomain.Scope},
			"bearer_methods_supported": []string{"header"},
			"telescope_grpc_url":       h.grpcURL,
		})
	default:
		c.JSON(http.StatusNotFound, gin.H{"error": "not_found"})
	}
}

func (h *Handler) names(resource, rest string) bool {
	u, err := url.Parse(resource)
	if err != nil {
		return false
	}
	return rest == u.Path || rest == strings.TrimPrefix(u.Path, strings.TrimRight(h.basePath, "/"))
}

func (h *Handler) authorize(c *gin.Context) {
	noStore(c)
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		next := common.JoinBasePath(h.basePath, AuthorizePath)
		if c.Request.URL.RawQuery != "" {
			next += "?" + c.Request.URL.RawQuery
		}
		c.Redirect(http.StatusSeeOther, common.JoinBasePath(h.basePath, "/login")+"?next="+url.QueryEscape(next))
		return
	}
	allowed, err := h.throttle.TakeUser(c.Request.Context(), AuthorizeRule, info.Username)
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: throttle failed", slog.String("error", err.Error()))
		page(c, http.StatusServiceUnavailable, "Authorization is unavailable", "Telescope cannot check the request limit right now. Try again later.")
		return
	}
	if !allowed {
		count(endpointAuthorize, outcomeThrottled)
		c.Header("Retry-After", retryAfter(AuthorizeRule))
		page(c, http.StatusTooManyRequests, "Too many requests", "Too many authorization requests. Wait and try again.")
		return
	}

	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil {
		page(c, http.StatusBadRequest, "This request cannot be authorized", "the query of the request cannot be read")
		return
	}
	if name := repeated(q); name != "" {
		page(c, http.StatusBadRequest, "This request cannot be authorized", name+" is given more than once")
		return
	}
	req, err := h.svc.Authorize(c.Request.Context(), model.PrincipalFrom(info), oauthdomain.AuthorizeInput{
		ClientID:            q.Get("client_id"),
		RedirectURI:         q.Get("redirect_uri"),
		ResponseType:        q.Get("response_type"),
		State:               q.Get("state"),
		CodeChallenge:       q.Get("code_challenge"),
		CodeChallengeMethod: q.Get("code_challenge_method"),
		Resource:            q.Get("resource"),
		Scope:               q.Get("scope"),
		GrantName:           q.Get(GrantNameParam),
		OnlySet:             q.Get(GrantSetParam),
	})
	var clientErr *oauthdomain.ClientError
	var redirectErr *oauthdomain.RedirectError
	switch {
	case errors.As(err, &clientErr):
		count(endpointAuthorize, outcomeRefused)
		page(c, http.StatusBadRequest, "This request cannot be authorized", clientErr.Description)
	case errors.As(err, &redirectErr):
		count(endpointAuthorize, outcomeRefused)
		c.Redirect(http.StatusFound, redirectErr.Location)
	case err != nil:
		count(endpointAuthorize, outcomeError)
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: authorize failed", slog.String("error", err.Error()))
		page(c, http.StatusInternalServerError, "Authorization failed", "The cause is in the server log.")
	default:
		count(endpointAuthorize, outcomeOK)
		c.Redirect(http.StatusFound, common.JoinBasePath(h.basePath, ConsentPath)+"?request="+url.QueryEscape(req.ID))
	}
}

func (h *Handler) token(c *gin.Context) {
	noStore(c)
	if !h.admit(c, TokenRule, endpointCode) {
		return
	}
	form, ok := h.form(c)
	if !ok {
		return
	}
	var (
		tokens   oauthdomain.Tokens
		err      error
		endpoint = endpointCode
	)
	switch form.Get("grant_type") {
	case grantAuthorizationCode:
		tokens, err = h.svc.Exchange(c.Request.Context(), oauthdomain.ExchangeInput{
			Code:         form.Get("code"),
			CodeVerifier: form.Get("code_verifier"),
			ClientID:     form.Get("client_id"),
			RedirectURI:  form.Get("redirect_uri"),
			Resource:     form.Get("resource"),
		})
	case grantRefreshToken:
		endpoint = endpointRefresh
		tokens, err = h.svc.Refresh(c.Request.Context(), oauthdomain.RefreshInput{
			RefreshToken: form.Get("refresh_token"),
			ClientID:     form.Get("client_id"),
			Resource:     form.Get("resource"),
		})
	case oauthdomain.DeviceGrantType:
		endpoint = endpointDevice
		tokens, err = h.svc.DeviceToken(c.Request.Context(), oauthdomain.DeviceTokenInput{
			DeviceCode: form.Get("device_code"),
			ClientID:   form.Get("client_id"),
			Resource:   form.Get("resource"),
		})
	default:
		count(endpoint, outcomeRefused)
		c.JSON(http.StatusBadRequest, gin.H{
			"error":             "unsupported_grant_type",
			"error_description": "grant_type must be authorization_code or refresh_token",
		})
		return
	}
	var refused *oauthdomain.Error
	if errors.As(err, &refused) {
		if refused.Code == oauthdomain.CodeAuthorizationPending || refused.Code == oauthdomain.CodeSlowDown {
			count(endpoint, outcomePending)
		} else {
			count(endpoint, outcomeRefused)
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": refused.Code, "error_description": refused.Description})
		return
	}
	if err != nil {
		count(endpoint, outcomeError)
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: token failed", slog.String("error", err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	count(endpoint, outcomeOK)
	body := gin.H{
		"access_token":  tokens.AccessToken,
		"token_type":    "Bearer",
		"expires_in":    int(tokens.ExpiresIn.Seconds()),
		"refresh_token": tokens.RefreshToken,
		"scope":         tokens.Scope,
	}
	if tokens.Grant != "" {
		body["telescope_grant"] = tokens.Grant
		body["telescope_grant_set"] = tokens.GrantSet
	}
	c.JSON(http.StatusOK, body)
}

func (h *Handler) revoke(c *gin.Context) {
	noStore(c)
	if !h.admit(c, RevokeRule, endpointRevoke) {
		return
	}
	form, ok := h.form(c)
	if !ok {
		return
	}
	if err := h.svc.Revoke(c.Request.Context(), form.Get("token")); err != nil {
		count(endpointRevoke, outcomeError)
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: revoke failed", slog.String("error", err.Error()))
		c.JSON(http.StatusInternalServerError, gin.H{"error": "server_error"})
		return
	}
	count(endpointRevoke, outcomeOK)
	c.Status(http.StatusOK)
}

func (h *Handler) admit(c *gin.Context, rule auth.ThrottleRule, endpoint string) bool {
	allowed, err := h.throttle.TakeAddr(c.Request.Context(), rule, c.ClientIP())
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError, "oauth: throttle failed", slog.String("error", err.Error()))
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "temporarily_unavailable"})
		return false
	}
	if !allowed {
		count(endpoint, outcomeThrottled)
		c.Header("Retry-After", retryAfter(rule))
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":             "slow_down",
			"error_description": "too many requests from this address, wait and try again",
		})
		return false
	}
	return true
}

func (h *Handler) form(c *gin.Context) (url.Values, bool) {
	if err := c.Request.ParseForm(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":             oauthdomain.CodeInvalidRequest,
			"error_description": "the body of the request cannot be read",
		})
		return nil, false
	}
	form := c.Request.PostForm
	if name := repeated(form); name != "" {
		c.JSON(http.StatusBadRequest, gin.H{
			"error":             oauthdomain.CodeInvalidRequest,
			"error_description": name + " is given more than once",
		})
		return nil, false
	}
	return form, true
}

func repeated(values url.Values) string {
	names := make([]string, 0, len(values))
	for name, list := range values {
		if len(list) > 1 {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

func retryAfter(rule auth.ThrottleRule) string {
	return strconv.Itoa(int(rule.Window.Seconds()))
}

func noStore(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Pragma", "no-cache")
}

func page(c *gin.Context, status int, title, text string) {
	c.Data(status, "text/html; charset=utf-8", []byte(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Telescope</title></head>
<body style="font-family:system-ui;max-width:30rem;margin:4rem auto;padding:0 1rem">
<h1>`+html.EscapeString(title)+`</h1>
<p>`+html.EscapeString(text)+`</p>
</body></html>`))
}
