package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"

	"github.com/iamtelescope/telescope/internal/auth"
	githubauth "github.com/iamtelescope/telescope/internal/auth/github"
	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/observability"
	"github.com/iamtelescope/telescope/internal/response"
	apitokenshandler "github.com/iamtelescope/telescope/internal/web/handlers/apitokens"
	confighandler "github.com/iamtelescope/telescope/internal/web/handlers/config"
	connshandler "github.com/iamtelescope/telescope/internal/web/handlers/connections"
	guardrailshandler "github.com/iamtelescope/telescope/internal/web/handlers/guardrails"
	rbachandler "github.com/iamtelescope/telescope/internal/web/handlers/rbac"
	svhandler "github.com/iamtelescope/telescope/internal/web/handlers/savedviews"
	sahandler "github.com/iamtelescope/telescope/internal/web/handlers/serviceaccounts"
	srvhandler "github.com/iamtelescope/telescope/internal/web/handlers/services"
	srchandler "github.com/iamtelescope/telescope/internal/web/handlers/sources"
	usershandler "github.com/iamtelescope/telescope/internal/web/handlers/users"
	versionhandler "github.com/iamtelescope/telescope/internal/web/handlers/version"
	"github.com/iamtelescope/telescope/internal/web/middleware"
	"github.com/iamtelescope/telescope/internal/web/ui"
	"github.com/iamtelescope/telescope/internal/web/webresp"
)

var untraced = map[string]struct{}{
	"/healthz": {},
	"/readyz":  {},
}

const readinessPingTimeout = 2 * time.Second

type Routes interface {
	RegisterRoutes(r gin.IRouter)
}

type PublicRoutes interface {
	RegisterPublicRoutes(r gin.IRouter)
}

func NewRouter(
	logger *slog.Logger,
	basePath string,
	trustedProxies []string,
	pinger common.Pinger,
	authHandler *auth.Handler,
	githubHandler *githubauth.Handler,
	oidcHandlers []*oidcauth.Handler,
	uiHandler *ui.Handler,
	usersHandler *usershandler.Handler,
	rbacHandler *rbachandler.Handler,
	configHandler *confighandler.Handler,
	apiTokensHandler *apitokenshandler.Handler,
	connectionsHandler *connshandler.Handler,
	sourcesHandler *srchandler.Handler,
	savedViewsHandler *svhandler.Handler,
	servicesHandler *srvhandler.Handler,
	serviceAccountsHandler *sahandler.Handler,
	limitsHandler *guardrailshandler.Handler,
	more ...Routes,
) *gin.Engine {
	engine := gin.New()

	engine.HandleMethodNotAllowed = true
	engine.UseRawPath = true

	if err := engine.SetTrustedProxies(trustedProxies); err != nil {
		logger.Error("invalid http.trusted_proxies, falling back to no trusted proxies",
			"error", err.Error())
		_ = engine.SetTrustedProxies(nil)
	}
	if len(trustedProxies) == 0 {
		logger.Info("no trusted proxies configured",
			"note", "X-Forwarded-For is ignored and the direct peer address is used for rate limiting and audit logs")
	}

	if delay := devRequestDelay(logger); delay > 0 {
		engine.Use(artificialDelay(delay))
	}

	engine.Use(
		otelgin.Middleware(observability.ServiceName, otelgin.WithFilter(func(req *http.Request) bool {
			_, skip := untraced[req.URL.Path]
			return !skip
		})),
		middleware.RequestID(),
		middleware.AuditMeta(),
		middleware.RoleBook(),
		middleware.Recovery(logger),

		middleware.BodyLimit(middleware.MaxBodyBytes),

		authHandler.CSRFMiddleware(),
		middleware.Logging(logger),
		middleware.Metrics(),

		middleware.EnvelopeErrors(logger),

		authHandler.SessionMiddleware(),
	)

	engine.GET("/healthz", func(c *gin.Context) {
		c.String(http.StatusOK, "ok")
	})

	engine.GET("/readyz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), readinessPingTimeout)
		defer cancel()
		if err := pinger.Ping(ctx); err != nil {
			if !errors.Is(err, common.ErrDraining) {
				logger.LogAttrs(c.Request.Context(), slog.LevelWarn, "readiness probe failed",
					slog.String("error", err.Error()),
				)
			}
			c.String(http.StatusServiceUnavailable, "not ready")
			return
		}
		c.String(http.StatusOK, "ok")
	})

	authHandler.RegisterRoutes(engine)

	if githubHandler != nil {
		githubHandler.RegisterRoutes(engine)
	} else {
		engine.GET("/login/github", disabledProvider)
		engine.GET("/login/github/callback", disabledProvider)
	}

	for _, h := range oidcHandlers {
		h.RegisterRoutes(engine)
	}
	engine.GET(oidcauth.StartPath(":slug"), disabledProvider)
	engine.GET(oidcauth.CallbackPath(":slug"), disabledProvider)

	for _, r := range more {
		if public, ok := r.(PublicRoutes); ok {
			public.RegisterPublicRoutes(engine)
		}
	}

	engine.Use(auth.RequireAuth(basePath))
	engine.Use(webresp.IgnoreManager())
	if limitsHandler != nil {
		engine.Use(limitsHandler.APIRateLimit())
	}

	engine.GET("/user", userPage)

	usersHandler.RegisterRoutes(engine)
	rbacHandler.RegisterRoutes(engine)
	configHandler.RegisterRoutes(engine)
	versionhandler.NewHandler().RegisterRoutes(engine)
	apiTokensHandler.RegisterRoutes(engine)
	connectionsHandler.RegisterRoutes(engine)
	sourcesHandler.RegisterRoutes(engine)
	savedViewsHandler.RegisterRoutes(engine)
	servicesHandler.RegisterRoutes(engine)
	if limitsHandler != nil {
		limitsHandler.RegisterRoutes(engine)
	}
	if serviceAccountsHandler != nil {
		serviceAccountsHandler.RegisterRoutes(engine)
	}

	for _, r := range more {
		r.RegisterRoutes(engine)
	}
	uiHandler.RegisterRoutes(engine)

	return engine
}

const devRequestDelayEnv = "TELESCOPE_DEV_REQUEST_DELAY"

func devRequestDelay(logger *slog.Logger) time.Duration {
	raw := os.Getenv(devRequestDelayEnv)
	if raw == "" {
		return 0
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("ignoring "+devRequestDelayEnv, "value", raw, "want", "a positive duration such as 1s")
		return 0
	}
	logger.Warn("artificial request delay is ENABLED", "delay", d, "env", devRequestDelayEnv)
	return d
}

func artificialDelay(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		select {
		case <-time.After(d):
		case <-c.Request.Context().Done():
		}
		c.Next()
	}
}

func disabledProvider(c *gin.Context) {
	c.JSON(http.StatusNotFound, response.New().MarkFailedMessage("not found"))
}

func userPage(c *gin.Context) {
	info, ok := common.UserInfoFromContext(c.Request.Context())
	if !ok {
		c.String(http.StatusInternalServerError, "no user in context")
		return
	}
	body := fmt.Sprintf(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Telescope &mdash; Profile</title>
<style>
body { font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
       max-width: 30rem; margin: 4rem auto; padding: 0 1rem; line-height: 1.6; color: #1f2937; }
h1 { font-size: 1.25rem; margin-bottom: 1rem; }
.row { margin: 0.5rem 0; }
.label { color: #6b7280; font-size: 0.85rem; }
button { padding: 0.4rem 1rem; background: #2563eb; color: #fff; border: 0; border-radius: 4px; cursor: pointer; }
button:hover { background: #1d4ed8; }
</style></head><body>
<h1>Profile</h1>
<div class="row"><div class="label">Username</div>%s</div>
<div class="row"><div class="label">User ID</div>%d</div>
<form method="POST" action="/logout" style="margin-top: 2rem">
  <button type="submit">Sign out</button>
</form>
</body></html>`, html.EscapeString(info.Username), info.ID)
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(body))
}
