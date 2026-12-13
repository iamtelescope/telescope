package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/response"
	"github.com/iamtelescope/telescope/internal/store"
)

const SessionCookieName = "sessionid"

const sessionLookupTimeout = 2 * time.Second

type CookieConfig struct {
	Secure bool

	BasePath string
}

const hostCookiePrefix = "__Host-"

func (c CookieConfig) Name(base string) string {
	if !c.Secure {
		return base
	}
	name := hostCookiePrefix + base
	if c.BasePath != "" {
		sum := sha256.Sum256([]byte(c.BasePath))
		name += "-" + hex.EncodeToString(sum[:4])
	}
	return name
}

func (c CookieConfig) Path(scoped string) string {
	if c.Secure {
		return "/"
	}
	return scoped
}

func (c CookieConfig) cookiePath() string {
	return c.Path(common.CookiePath(c.BasePath))
}

func (c CookieConfig) SessionCookie() string { return c.Name(SessionCookieName) }

func (c CookieConfig) CSRFCookie() string { return c.Name(CSRFCookieName) }

func (h *Handler) SessionMiddleware() gin.HandlerFunc {
	return newSessionMiddleware(h.store, h.logger, h.cookieCfg)
}

func newSessionMiddleware(s store.Store, logger *slog.Logger, cookieCfg CookieConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		ck, err := c.Cookie(cookieCfg.SessionCookie())
		if err != nil || ck == "" {
			c.Next()
			return
		}

		if !looksLikeSessionKey(ck) {
			clearSessionCookie(c, cookieCfg)
			c.Next()
			return
		}

		ctx, cancel := context.WithTimeout(c.Request.Context(), sessionLookupTimeout)
		defer cancel()

		sess, u, err := LoadSession(ctx, s, ck)
		if err != nil {
			logger.LogAttrs(c.Request.Context(), slog.LevelWarn,
				"session lookup failed", slog.String("error", err.Error()))

			c.Next()
			return
		}
		if sess == nil {
			clearSessionCookie(c, cookieCfg)
			c.Next()
			return
		}

		info := &common.UserInfo{
			ID:       u.ID,
			Username: u.Username,
			Kind:     u.Kind,
			Method:   common.AuthMethodSession,
		}
		ctx = common.WithUserInfo(c.Request.Context(), info)
		ctx = store.WithUser(ctx, u)
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

var publicExactPaths = map[string]struct{}{
	"/login":       {},
	"/signup":      {},
	"/logout":      {},
	"/favicon.ico": {},
	"/healthz":     {},
	"/readyz":      {},
}

var publicPathPrefixes = []string{
	"/static/",
	"/auth/assets/",
}

func RequireAuth(basePath string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if isPublicPath(c.Request.URL.Path) {
			c.Next()
			return
		}

		if _, ok := common.UserInfoFromContext(c.Request.Context()); ok {
			c.Next()
			return
		}

		path := c.Request.URL.Path
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/ui/") || !acceptsHTML(c.Request) {
			c.AbortWithStatusJSON(http.StatusUnauthorized,
				response.New().MarkFailedMessage("authentication required"))
			return
		}

		next := ""
		if c.Request.Method == http.MethodGet {
			next = "?next=" + url.QueryEscape(common.JoinBasePath(basePath, path))
		}
		c.Redirect(http.StatusSeeOther, common.JoinBasePath(basePath, "/login")+next)
		c.Abort()
	}
}

func isPublicPath(path string) bool {
	if _, ok := publicExactPaths[path]; ok {
		return true
	}
	for _, p := range publicPathPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

func acceptsHTML(r *http.Request) bool {
	accept := r.Header.Get("Accept")
	return accept == "" || strings.Contains(accept, "text/html") || strings.Contains(accept, "*/*")
}

func looksLikeSessionKey(s string) bool {
	if len(s) != 43 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c <= 0x20 || c == 0x7f {
			return false
		}
	}
	if _, err := base64.RawURLEncoding.DecodeString(s); err != nil {
		return false
	}
	return true
}

func clearSessionCookie(c *gin.Context, cfg CookieConfig) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     cfg.SessionCookie(),
		Value:    "",
		Path:     cfg.cookiePath(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   cfg.Secure,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
	})
}

func setSessionCookie(c *gin.Context, cfg CookieConfig, key string, lifetime time.Duration) {
	SetSessionCookie(c.Writer, cfg, key, lifetime)
}

func SetSessionCookie(w http.ResponseWriter, cfg CookieConfig, key string, lifetime time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     cfg.SessionCookie(),
		Value:    key,
		Path:     cfg.cookiePath(),
		MaxAge:   int(lifetime.Seconds()),
		HttpOnly: true,
		Secure:   cfg.Secure,
		SameSite: http.SameSiteLaxMode,
	})
}
