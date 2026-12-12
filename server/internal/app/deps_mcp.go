package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/mcpapi"
	"github.com/iamtelescope/telescope/internal/mcpapi/tools"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/version"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

func mcpAuthenticate(check func(ctx context.Context, token string) (context.Context, error)) mcpapi.Authenticate {
	return func(ctx context.Context, token string) (context.Context, error) {
		authed, err := check(ctx, token)
		if errors.Is(err, auth.ErrInvalidToken) {
			return ctx, fmt.Errorf("%w: %s", mcpapi.ErrInvalidToken, err.Error())
		}
		return authed, err
	}
}

func buildMCPHandler(cfg config.Config, s store.Store, settings settingsdomain.Service, limits guardrails.Service, deps tools.Deps, logger *slog.Logger) *mcpapi.Handler {
	opts := mcpapi.Options{
		Enabled:        cfg.MCP.IsEnabled(),
		Access:         settings,
		Limiter:        limits,
		AllowedOrigins: cfg.MCP.AllowedOrigins,
		Version:        version.String(),
		Tools:          tools.All(deps),
		PrepareTools:   tools.Prepare(deps),
		Logger:         logger,
		AuthenticateKey: mcpAuthenticate(func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateAPIToken(ctx, s, logger, token)
		}),
	}
	if !opts.Enabled {
		logger.Info("the MCP endpoint is off (mcp.enabled is false)")
		return mcpapi.NewHandler(opts)
	}
	if addrs, reason := cfg.OAuthAddresses(); reason == "" {
		opts.ResourceMetadataURL = addrs.Issuer + oauthhandler.ProtectedResourceMetadataPath
		opts.AuthenticateOAuth = mcpAuthenticate(func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateOAuthToken(ctx, s, logger, token, addrs.Resource)
		})
	}
	return mcpapi.NewHandler(opts)
}
