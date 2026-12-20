package oauth

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/web/weblist"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

const (
	requestGone = "This authorization request is not open any more. Start again from the client."
	oauthOff    = "OAuth for MCP clients is off on this server"
)

type consentResponse struct {
	Request                 requestResponse `json:"request"`
	Sets                    []setResponse   `json:"sets"`
	ManageDefaultTTLSeconds int64           `json:"manage_default_ttl_seconds"`
	ManageMaxTTLSeconds     int64           `json:"manage_max_ttl_seconds"`
}

type requestResponse struct {
	ID          string    `json:"id"`
	ClientID    string    `json:"client_id"`
	ClientName  string    `json:"client_name"`
	Builtin     bool      `json:"builtin"`
	CLI         bool      `json:"cli"`
	NameHint    string    `json:"name_hint"`
	RedirectURI string    `json:"redirect_uri"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type setResponse struct {
	Name         string               `json:"name"`
	NeedsUntil   bool                 `json:"needs_until"`
	PicksSources bool                 `json:"picks_sources"`
	Permissions  []permissionResponse `json:"permissions"`
}

type permissionResponse struct {
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Dangerous   bool   `json:"dangerous"`
	Optional    bool   `json:"optional"`
	Missing     bool   `json:"missing"`
}

type approveRequest struct {
	Name     string     `json:"name"`
	Set      string     `json:"set"`
	RawQuery bool       `json:"raw_query"`
	Sources  []string   `json:"sources"`
	Until    *time.Time `json:"until"`
}

type connectionFormResponse struct {
	Connection              connectionResponse `json:"connection"`
	Sets                    []setResponse      `json:"sets"`
	ManageDefaultTTLSeconds int64              `json:"manage_default_ttl_seconds"`
	ManageMaxTTLSeconds     int64              `json:"manage_max_ttl_seconds"`
}

type redirectResponse struct {
	Redirect string `json:"redirect"`
}

type connectionResponse struct {
	Slug             string          `json:"slug"`
	Name             string          `json:"name"`
	ClientID         string          `json:"client_id"`
	Builtin          bool            `json:"builtin"`
	CLI              bool            `json:"cli"`
	Set              string          `json:"set"`
	Scopes           []scopeResponse `json:"scopes"`
	CreatedAt        time.Time       `json:"created_at"`
	LastUsedAt       *time.Time      `json:"last_used_at"`
	ExpiresAt        *time.Time      `json:"expires_at"`
	RefreshExpiresAt *time.Time      `json:"refresh_expires_at"`
}

type scopeResponse struct {
	Kind        string     `json:"kind"`
	Object      *objectRef `json:"object"`
	Permissions []string   `json:"permissions"`
}

type objectRef struct {
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func isConsentPath(p string) bool {
	parts := strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' })
	n := len(parts)
	return n >= 2 && strings.EqualFold(parts[n-2], "oauth") &&
		(strings.EqualFold(parts[n-1], "consent") || strings.EqualFold(parts[n-1], "device"))
}

func noFraming(c *gin.Context) {
	if isConsentPath(c.Request.URL.Path) {
		c.Header("Content-Security-Policy", "frame-ancestors 'none'")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Cache-Control", "no-store")
	}
	c.Next()
}

func (h *Handler) caller(c *gin.Context) (model.Principal, bool) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, response.New().MarkFailedMessage("authentication required"))
		return model.Principal{}, false
	}
	if !h.enabled() {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(oauthOff))
		return model.Principal{}, false
	}
	return model.PrincipalFrom(info), true
}

func (h *Handler) getRequest(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	consent, err := h.svc.Pending(c.Request.Context(), u, c.Param("id"))
	if errors.Is(err, oauthdomain.ErrRequestNotFound) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(requestGone))
		return
	}
	if err != nil {
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(toConsentResponse(consent)))
}

func (h *Handler) postApprove(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body approveRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	location, fields, err := h.svc.Approve(c.Request.Context(), u, c.Param("id"), grantOf(body))
	h.decided(c, endpointApprove, location, fields, err)
}

func (h *Handler) postDeny(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	location, err := h.svc.Deny(c.Request.Context(), u, c.Param("id"))
	h.decided(c, endpointDeny, location, nil, err)
}

func (h *Handler) decided(c *gin.Context, endpoint, location string, fields oauthdomain.FieldErrors, err error) {
	switch {
	case errors.Is(err, oauthdomain.ErrRequestNotFound):
		count(endpoint, outcomeRefused)
		c.JSON(http.StatusOK, response.New().MarkFailedMessage(requestGone))
	case err != nil:
		count(endpoint, outcomeError)
		webresp.Internal(c, err)
	case len(fields) > 0:
		count(endpoint, outcomeRefused)
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
	default:
		count(endpoint, outcomeOK)
		c.JSON(http.StatusOK, response.New().WithData(redirectResponse{Redirect: location}))
	}
}

func (h *Handler) getConnections(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	params, err := weblist.Parse(c)
	if err != nil {
		weblist.RespondInvalid(c, err)
		return
	}
	list, err := h.svc.Connections(c.Request.Context(), u, oauthdomain.ListQuery{
		Search: params.Search, Sort: params.Sort, Page: params.Page,
	})
	if errors.Is(err, oauthdomain.ErrForbidden) {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("manage_own_tokens is needed to see connections"))
		return
	}
	if err != nil {
		if weblist.RespondInvalid(c, err) {
			return
		}
		webresp.Internal(c, err)
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(weblist.NewPage(list, toConnectionResponse)))
}

func grantOf(body approveRequest) oauthdomain.Grant {
	return oauthdomain.Grant{
		Name: body.Name, Set: body.Set, RawQuery: body.RawQuery, Sources: body.Sources, Until: body.Until,
	}
}

func (h *Handler) connectionRefused(c *gin.Context, err error) bool {
	switch {
	case errors.Is(err, oauthdomain.ErrConnectionNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("connection not found"))
	case errors.Is(err, oauthdomain.ErrForbidden):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("manage_own_tokens is needed to manage connections"))
	case err != nil:
		webresp.Internal(c, err)
	default:
		return false
	}
	return true
}

func (h *Handler) getConnection(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	form, err := h.svc.Connection(c.Request.Context(), u, c.Param("slug"))
	if h.connectionRefused(c, err) {
		return
	}
	c.JSON(http.StatusOK, response.New().WithData(connectionFormResponse{
		Connection:              toConnectionResponse(form.Connection),
		Sets:                    toSetResponses(form.Sets),
		ManageDefaultTTLSeconds: int64(form.ManageDefaultTTL.Seconds()),
		ManageMaxTTLSeconds:     int64(form.ManageMaxTTL.Seconds()),
	}))
}

func (h *Handler) patchConnection(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	var body approveRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("invalid request body"))
		return
	}
	fields, err := h.svc.UpdateConnection(c.Request.Context(), u, c.Param("slug"), grantOf(body))
	if h.connectionRefused(c, err) {
		return
	}
	if len(fields) > 0 {
		c.JSON(http.StatusOK, response.New().MarkInvalid(fields, nil))
		return
	}
	c.JSON(http.StatusOK, response.New().AddMessage("The connection has been updated"))
}

func (h *Handler) deleteConnection(c *gin.Context) {
	u, ok := h.caller(c)
	if !ok {
		return
	}
	err := h.svc.RevokeConnection(c.Request.Context(), u, c.Param("slug"))
	switch {
	case errors.Is(err, oauthdomain.ErrConnectionNotFound):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("connection not found"))
	case errors.Is(err, oauthdomain.ErrForbidden):
		c.JSON(http.StatusOK, response.New().MarkFailedMessage("manage_own_tokens is needed to revoke connections"))
	case err != nil:
		webresp.Internal(c, err)
	default:
		c.JSON(http.StatusOK, response.New().AddMessage("The connection has been revoked"))
	}
}

func toConsentResponse(in oauthdomain.Consent) consentResponse {
	out := consentResponse{
		Request: requestResponse{
			ID:          in.Request.ID,
			ClientID:    in.Request.ClientID,
			ClientName:  in.Request.ClientName,
			Builtin:     in.Builtin,
			CLI:         in.CLI,
			NameHint:    in.Request.NameHint,
			RedirectURI: in.Request.RedirectURI,
			ExpiresAt:   in.Request.ExpiresAt.UTC(),
		},
		Sets:                    toSetResponses(in.Sets),
		ManageDefaultTTLSeconds: int64(in.ManageDefaultTTL.Seconds()),
		ManageMaxTTLSeconds:     int64(in.ManageMaxTTL.Seconds()),
	}
	return out
}

func toSetResponses(sets []oauthdomain.SetInfo) []setResponse {
	out := make([]setResponse, 0, len(sets))
	for _, set := range sets {
		sr := setResponse{Name: set.Name, NeedsUntil: set.NeedsUntil, PicksSources: set.PicksSources, Permissions: []permissionResponse{}}
		add := func(kind string, names []string, optional, missing bool) {
			for _, name := range names {
				sr.Permissions = append(sr.Permissions, permissionResponse{
					Kind:        kind,
					Name:        name,
					Description: describe(kind, name),
					Dangerous:   oauthdomain.IsDangerous(kind, name),
					Optional:    optional,
					Missing:     missing,
				})
			}
		}
		add(rbac.RoleKindSource, set.Source, false, false)
		add(rbac.RoleKindSource, set.Optional, true, false)
		add(rbac.RoleKindConnection, set.Connection, false, false)
		add(rbac.RoleKindGlobal, set.Global, false, false)
		add(rbac.RoleKindGlobal, set.GlobalMissing, false, true)
		out = append(out, sr)
	}
	return out
}

func describe(kind, name string) string {
	catalog := rbac.TokenScopeCatalog()[kind]
	i := slices.IndexFunc(catalog, func(p rbac.Permission) bool { return p.Name == name })
	if i < 0 {
		return name
	}
	return catalog[i].Description
}

func toConnectionResponse(in oauthdomain.Connection) connectionResponse {
	out := connectionResponse{
		Slug:             in.Slug,
		Name:             in.Name,
		ClientID:         in.ClientID,
		Builtin:          in.Builtin,
		CLI:              in.CLI,
		Set:              in.Set,
		Scopes:           make([]scopeResponse, 0, len(in.Scopes)),
		CreatedAt:        in.CreatedAt.UTC(),
		LastUsedAt:       in.LastUsedAt,
		ExpiresAt:        in.ExpiresAt,
		RefreshExpiresAt: in.RefreshExpiresAt,
	}
	for _, sc := range in.Scopes {
		out.Scopes = append(out.Scopes, scopeResponse{Kind: sc.Kind, Object: objectOf(sc), Permissions: sc.Permissions})
	}
	return out
}

func objectOf(sc store.APITokenScope) *objectRef {
	switch {
	case sc.SourceSlug != nil:
		return &objectRef{Slug: *sc.SourceSlug, Name: deref(sc.SourceName)}
	case sc.ConnectionSlug != nil:
		return &objectRef{Slug: *sc.ConnectionSlug, Name: deref(sc.ConnectionName)}
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
