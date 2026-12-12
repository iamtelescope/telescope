package app

import (
	"log/slog"
	"strings"

	"github.com/iamtelescope/telescope/internal/auth"
	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

func buildOIDCHandlers(cfg config.Config, s store.Store, rec *audit.Recorder, logger *slog.Logger, renderError auth.ErrorRenderer) []*oidcauth.Handler {
	out := make([]*oidcauth.Handler, 0, len(cfg.Auth.Providers.OIDC))
	for _, o := range cfg.Auth.Providers.OIDC {
		if strings.HasPrefix(o.IssuerURL, "http://") {
			logger.Warn("oidc issuer is plaintext http: discovery, the JWKS fetch and the code exchange "+
				"send the client secret and every ID token in the clear. "+
				"allow_insecure_issuer is for development only",
				slog.String("provider", o.ProviderName()), slog.String("issuer", o.IssuerURL))
		}
		redirect := o.RedirectURI
		if redirect == "" {
			redirect = oidcRedirectURL(cfg.HTTP, o.Slug)
		}
		h := oidcauth.NewHandler(
			oidcauth.Config{
				Audit:          rec,
				Slug:           o.Slug,
				Name:           o.DisplayName(),
				ClientID:       o.ClientID,
				ClientSecret:   o.ClientSecret,
				IssuerURL:      o.IssuerURL,
				RedirectURL:    redirect,
				Scopes:         strings.Fields(o.Scope),
				PKCE:           o.PKCE(),
				DefaultGroup:   o.DefaultGroup,
				UsernameClaim:  o.UsernameClaim,
				RequiredClaims: o.RequiredClaims,
				GroupsClaim:    o.GroupsClaim,
				GroupMapping:   o.GroupMapping,
				BasePath:       cfg.BasePath(),
				RenderError:    renderError,
			},
			s,
			logger,
			cookieConfig(cfg),
		)
		if h != nil {
			out = append(out, h)
		}
	}
	return out
}

func oidcLoginProviders(cfg config.Config) []auth.LoginProvider {
	out := make([]auth.LoginProvider, 0, len(cfg.Auth.Providers.OIDC))
	for _, o := range cfg.Auth.Providers.OIDC {
		out = append(out, auth.LoginProvider{Slug: o.Slug, Name: o.DisplayName(), Provider: o.ProviderName(), Icon: o.IconName(), ButtonText: o.ButtonLabel()})
	}
	return out
}

func oidcRedirectURL(h config.HTTPConfig, slug string) string {
	if h.PublicBaseURL != "" {
		return strings.TrimRight(h.PublicBaseURL, "/") + oidcauth.CallbackPath(slug)
	}
	host := h.Addr
	if len(host) > 0 && host[0] == ':' {
		host = "localhost" + host
	}
	return "http://" + host + oidcauth.CallbackPath(slug)
}
