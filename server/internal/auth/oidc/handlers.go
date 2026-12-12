package oidc

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	gooidc "github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
)

const displayNameMaxLen = 256

const callbackTimeout = 30 * time.Second

func (h *Handler) RegisterRoutes(engine *gin.Engine) {
	engine.GET(StartPath(h.cfg.Slug), h.getStart)
	engine.GET(h.callbackPath, h.getCallback)
}

func (h *Handler) getStart(c *gin.Context) {
	if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
		c.Redirect(http.StatusSeeOther, h.postAuthPath())
		return
	}

	oauthCfg, _, err := h.initProvider(c.Request.Context())
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError,
			"oidc: discovery failed", slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailProviderUnreachable)
		return
	}

	state, err := newStateValue()
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError,
			"oidc: generate state", slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusInternalServerError, auth.FailInternal)
		return
	}
	h.setFlowCookie(c.Writer, h.stateCookie, state)

	nonce, err := newStateValue()
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError,
			"oidc: generate nonce", slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusInternalServerError, auth.FailInternal)
		return
	}
	h.setFlowCookie(c.Writer, h.nonceCookie, nonce)

	opts := []oauth2.AuthCodeOption{gooidc.Nonce(nonce)}
	if h.cfg.PKCE {
		verifier := oauth2.GenerateVerifier()
		h.setFlowCookie(c.Writer, h.pkceCookie, verifier)
		opts = append(opts, oauth2.S256ChallengeOption(verifier))
	}
	c.Redirect(http.StatusSeeOther, oauthCfg.AuthCodeURL(state, opts...))
}

func (h *Handler) getCallback(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), callbackTimeout)
	defer cancel()

	clearAll := func() {
		h.clearFlowCookie(c.Writer, h.stateCookie)
		h.clearFlowCookie(c.Writer, h.pkceCookie)
		h.clearFlowCookie(c.Writer, h.nonceCookie)
	}

	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		clearAll()
		h.logger.LogAttrs(ctx, slog.LevelInfo, "oidc: provider returned error",
			slog.String("error", errParam))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailProviderDenied)
		return
	}

	code := strings.TrimSpace(c.Query("code"))
	queryState := strings.TrimSpace(c.Query("state"))
	if code == "" || queryState == "" {
		clearAll()
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadRequest, auth.FailBadCallback)
		return
	}

	cookieState, err := c.Cookie(h.stateCookie)
	if err != nil || cookieState == "" {
		clearAll()
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailStateMissing)
		return
	}

	if len(cookieState) != len(queryState) ||
		subtle.ConstantTimeCompare([]byte(cookieState), []byte(queryState)) != 1 {
		clearAll()
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailStateMismatch)
		return
	}

	nonce, err := c.Cookie(h.nonceCookie)
	if err != nil || nonce == "" {
		clearAll()
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailNonceMissing)
		return
	}

	pkceVerifier := ""
	if h.cfg.PKCE {
		pkceVerifier, err = c.Cookie(h.pkceCookie)
		if err != nil || pkceVerifier == "" {
			clearAll()
			auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailVerifierMissing)
			return
		}
	}

	clearAll()

	oauthCfg, idVerifier, err := h.initProvider(ctx)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelError, "oidc: discovery failed",
			slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailProviderUnreachable)
		return
	}

	tokenCtx := context.WithValue(ctx, oauth2.HTTPClient, h.httpc)
	var exchangeOpts []oauth2.AuthCodeOption
	if h.cfg.PKCE {
		exchangeOpts = append(exchangeOpts, oauth2.VerifierOption(pkceVerifier))
	}
	token, err := oauthCfg.Exchange(tokenCtx, code, exchangeOpts...)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "oidc: token exchange failed",
			slog.String("error", sanitizeOAuth2Error(err)))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailTokenExchange)
		return
	}

	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || strings.TrimSpace(rawIDToken) == "" {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "oidc: token response has no id_token")
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailNoIDToken)
		return
	}

	idToken, err := idVerifier.Verify(ctx, rawIDToken)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "oidc: id token verification failed",
			slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailTokenRejected)
		return
	}

	if len(idToken.Nonce) != len(nonce) ||
		subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "oidc: id token nonce mismatch")
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailNonceMismatch)
		return
	}

	var claims idTokenClaims
	err = idToken.Claims(&claims)
	if err == nil {
		err = idToken.Claims(&claims.raw)
	}
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "oidc: claims decode failed",
			slog.String("error", err.Error()))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailTokenMalformed)
		return
	}
	if claims.Sub == "" {
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusBadGateway, auth.FailNoSubject)
		return
	}

	if claim, unmet := unmetRequiredClaim(claims.raw, h.cfg.RequiredClaims); unmet {
		h.logger.LogAttrs(ctx, slog.LevelInfo, "oidc: sign-in refused by required_claims",
			slog.String("claim", claim), slog.String("sub", claims.Sub))
		auth.RefuseProviderSignIn(ctx, h.store, h.cfg.Audit, h.logger, ProviderName(h.cfg.Slug), claims.Sub, auth.ReasonRequiredClaims)
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailNotAllowed)
		return
	}

	firstName, lastName := claims.firstLastName(h.cfg.UsernameClaim)
	_, sess, err := auth.ProviderSignIn(ctx, h.store, h.cfg.Audit, h.logger, auth.ProviderIdentity{
		Provider:        ProviderName(h.cfg.Slug),
		Subject:         claims.Sub,
		Username:        claims.username(h.cfg.UsernameClaim),
		FirstName:       firstName,
		LastName:        lastName,
		AvatarURL:       common.SafeAvatarURL(claims.Picture),
		CollisionSuffix: "-" + h.cfg.Slug,
		DefaultGroup:    h.cfg.DefaultGroup,
		Groups:          providerGroups(claims.raw, h.cfg.GroupsClaim, h.cfg.GroupMapping),
	})
	if err != nil {
		if errors.Is(err, auth.ErrUserInactive) {
			h.logger.LogAttrs(ctx, slog.LevelInfo, "oidc: rejecting inactive user",
				slog.String("sub", claims.Sub))
			auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusForbidden, auth.FailInactive)
			return
		}
		h.logger.LogAttrs(ctx, slog.LevelError, "oidc: sign-in failed",
			slog.String("error", err.Error()),
			slog.String("sub", claims.Sub))
		auth.FailSignIn(c, h.cfg.RenderError, ProviderName(h.cfg.Slug), http.StatusInternalServerError, auth.FailInternal)
		return
	}

	auth.SetSessionCookie(c.Writer, h.cookieCfg, sess.ID, auth.SessionLifetime())
	c.Redirect(http.StatusSeeOther, h.postAuthPath())
}

type idTokenClaims struct {
	Sub               string `json:"sub"`
	PreferredUsername string `json:"preferred_username"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	Name              string `json:"name"`
	GivenName         string `json:"given_name"`
	FamilyName        string `json:"family_name"`
	Picture           string `json:"picture"`

	raw map[string]any
}

func (cl idTokenClaims) username(claim string) string {
	fallback := "oidc-" + cl.Sub
	if claim != "" {
		value, _ := cl.raw[claim].(string)
		if u := strings.TrimSpace(value); u != "" {
			return common.SanitizeProviderUsername(u, fallback)
		}
		return common.SanitizeProviderUsername(fallback, fallback)
	}
	if u := strings.TrimSpace(cl.PreferredUsername); u != "" {
		return common.SanitizeProviderUsername(u, fallback)
	}
	if e := strings.TrimSpace(cl.Email); e != "" && cl.EmailVerified {
		return common.SanitizeProviderUsername(e, fallback)
	}
	return common.SanitizeProviderUsername(fallback, fallback)
}

func (cl idTokenClaims) displayName(claim string) string {
	n := strings.TrimSpace(cl.Name)
	if n == "" {
		n = cl.username(claim)
	}
	return truncateRunes(n, displayNameMaxLen)
}

func (cl idTokenClaims) firstLastName(claim string) (first, last string) {
	given := strings.TrimSpace(cl.GivenName)
	family := strings.TrimSpace(cl.FamilyName)
	if given == "" && family == "" {
		return cl.displayName(claim), ""
	}
	return truncateRunes(given, displayNameMaxLen), truncateRunes(family, displayNameMaxLen)
}

func sanitizeOAuth2Error(err error) string {
	var rerr *oauth2.RetrieveError
	if errors.As(err, &rerr) {
		status := 0
		if rerr.Response != nil {
			status = rerr.Response.StatusCode
		}
		return "oauth2 retrieve error: status=" + strconv.Itoa(status)
	}
	return err.Error()
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	out := make([]byte, 0, maxRunes*4)
	count := 0
	for _, r := range s {
		if count == maxRunes {
			break
		}
		out = utf8.AppendRune(out, r)
		count++
	}
	return string(out)
}
