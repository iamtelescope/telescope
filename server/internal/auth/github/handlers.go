package github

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

	"github.com/gin-gonic/gin"
	"golang.org/x/oauth2"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
)

const displayNameMaxLen = 256

const callbackTimeout = 30 * time.Second

func (h *Handler) RegisterRoutes(engine *gin.Engine) {
	engine.GET("/login/github", h.getStart)
	engine.GET("/login/github/callback", h.getCallback)
}

func (h *Handler) getStart(c *gin.Context) {
	if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
		c.Redirect(http.StatusSeeOther, h.postAuthPath())
		return
	}

	state, err := newStateValue()
	if err != nil {
		h.logger.LogAttrs(c.Request.Context(), slog.LevelError,
			"github oauth: generate state", slog.String("error", err.Error()))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusInternalServerError, auth.FailInternal)
		return
	}

	h.setStateCookie(c.Writer, state)
	url := h.oauthCfg.AuthCodeURL(state)
	c.Redirect(http.StatusSeeOther, url)
}

func (h *Handler) getCallback(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), callbackTimeout)
	defer cancel()

	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		h.clearStateCookie(c.Writer)
		h.logger.LogAttrs(ctx, slog.LevelInfo, "github oauth: provider returned error",
			slog.String("error", errParam))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusForbidden, auth.FailProviderDenied)
		return
	}

	code := strings.TrimSpace(c.Query("code"))
	queryState := strings.TrimSpace(c.Query("state"))
	if code == "" || queryState == "" {
		h.clearStateCookie(c.Writer)
		auth.FailSignIn(c, h.render, ProviderName, http.StatusBadRequest, auth.FailBadCallback)
		return
	}

	cookieState, err := c.Cookie(h.cookieCfg.Name(StateCookieName))
	if err != nil || cookieState == "" {
		h.clearStateCookie(c.Writer)
		auth.FailSignIn(c, h.render, ProviderName, http.StatusForbidden, auth.FailStateMissing)
		return
	}

	if len(cookieState) != len(queryState) ||
		subtle.ConstantTimeCompare([]byte(cookieState), []byte(queryState)) != 1 {
		h.clearStateCookie(c.Writer)
		auth.FailSignIn(c, h.render, ProviderName, http.StatusForbidden, auth.FailStateMismatch)
		return
	}

	h.clearStateCookie(c.Writer)

	tokenCtx := context.WithValue(ctx, oauth2.HTTPClient, h.httpc)
	token, err := h.oauthCfg.Exchange(tokenCtx, code)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "github oauth: token exchange failed",
			slog.String("error", sanitizeOAuth2Error(err)))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusBadGateway, auth.FailTokenExchange)
		return
	}
	if token == nil || strings.TrimSpace(token.AccessToken) == "" {
		auth.FailSignIn(c, h.render, ProviderName, http.StatusBadGateway, auth.FailTokenExchange)
		return
	}

	profile, err := h.fetchProfile(ctx, token.AccessToken)
	if err != nil {
		h.logger.LogAttrs(ctx, slog.LevelWarn, "github oauth: profile fetch failed",
			slog.String("error", err.Error()))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusBadGateway, auth.FailProfile)
		return
	}

	if err := h.verifyOrgMembership(ctx, token.AccessToken, h.orgs); err != nil {
		if errors.Is(err, errOrgNotMember) {
			auth.FailSignIn(c, h.render, ProviderName, http.StatusForbidden, auth.FailNotOrgMember)
			return
		}
		h.logger.LogAttrs(ctx, slog.LevelWarn, "github oauth: org check failed",
			slog.String("error", err.Error()),
			slog.Int64("github_user_id", profile.ID))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusBadGateway, auth.FailOrgCheck)
		return
	}

	providerUserID := strconv.FormatInt(profile.ID, 10)
	displayName := strings.TrimSpace(profile.Name)
	if displayName == "" {
		displayName = profile.Login
	}
	displayName = truncateRunes(displayName, displayNameMaxLen)

	_, sess, err := auth.ProviderSignIn(ctx, h.store, h.audit, h.logger, auth.ProviderIdentity{
		Provider:        ProviderName,
		Subject:         providerUserID,
		Username:        common.SanitizeProviderUsername(profile.Login, ProviderName+"-"+providerUserID),
		Login:           profile.Login,
		FirstName:       displayName,
		AvatarURL:       common.SafeAvatarURL(profile.AvatarURL),
		CollisionSuffix: usernameCollisionSuffix,
		DefaultGroup:    h.defGroup,
	})
	if err != nil {
		if errors.Is(err, auth.ErrUserInactive) {
			h.logger.LogAttrs(ctx, slog.LevelInfo, "github oauth: rejecting inactive user",
				slog.Int64("github_user_id", profile.ID))
			auth.FailSignIn(c, h.render, ProviderName, http.StatusForbidden, auth.FailInactive)
			return
		}
		h.logger.LogAttrs(ctx, slog.LevelError, "github oauth: sign-in failed",
			slog.String("error", err.Error()),
			slog.Int64("github_user_id", profile.ID))
		auth.FailSignIn(c, h.render, ProviderName, http.StatusInternalServerError, auth.FailInternal)
		return
	}

	auth.SetSessionCookie(c.Writer, h.cookieCfg, sess.ID, auth.SessionLifetime())
	c.Redirect(http.StatusSeeOther, h.postAuthPath())
}

const usernameCollisionSuffix = "-github"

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
