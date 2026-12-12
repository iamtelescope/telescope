package app

import (
	"log/slog"
	"strings"

	"github.com/iamtelescope/telescope/internal/auth"
	githubauth "github.com/iamtelescope/telescope/internal/auth/github"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

func buildGitHubHandler(cfg config.Config, s store.Store, rec *audit.Recorder, logger *slog.Logger, renderError auth.ErrorRenderer) *githubauth.Handler {
	g := cfg.Auth.Providers.GitHub
	if !g.Enabled {
		return nil
	}
	return githubauth.NewHandler(
		githubauth.Config{
			Audit:         rec,
			ClientID:      g.ClientID,
			ClientSecret:  g.Secret,
			Organizations: g.Organizations,
			DefaultGroup:  g.DefaultGroup,
			RedirectURL:   githubRedirectURL(cfg.HTTP),
			BasePath:      cfg.BasePath(),
			RenderError:   renderError,
		},
		s,
		logger,
		cookieConfig(cfg),
	)
}

func githubRedirectURL(h config.HTTPConfig) string {
	if h.PublicBaseURL != "" {
		return strings.TrimRight(h.PublicBaseURL, "/") + "/login/github/callback"
	}
	host := h.Addr
	if len(host) > 0 && host[0] == ':' {
		host = "localhost" + host
	}
	return "http://" + host + "/login/github/callback"
}
