package app

import (
	"log/slog"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	"github.com/iamtelescope/telescope/internal/store"
	oauthhandler "github.com/iamtelescope/telescope/internal/web/handlers/oauth"
)

func buildOAuthHandler(cfg config.Config, s store.Store, rec *audit.Recorder, limiterKey []byte, logger *slog.Logger) (*oauthhandler.Handler, oauthdomain.Service) {
	opts := oauthhandler.Options{
		Throttle: auth.NewThrottle(s, limiterKey),
		BasePath: cfg.BasePath(),
		Logger:   logger,
	}
	addrs, reason := cfg.OAuthAddresses()
	if reason != "" {
		logger.Info("OAuth for MCP clients is off", "reason", reason,
			"note", "set http.public_base_url to an https:// address, or to http:// on a loopback address, to turn it on")
		return oauthhandler.NewHandler(opts), nil
	}
	opts.Issuer = addrs.Issuer
	opts.Resource = addrs.Resource
	clients := oauthdomain.BuiltinClients()
	if docs := cfg.MCP.OAuth.ClientDocuments; docs.IsEnabled() {
		opts.ClientDocuments = true
		clients = oauthdomain.DocumentClients(oauthdomain.NewDocuments(oauthdomain.DocumentsConfig{
			Timeout:       docs.Timeout,
			MaxBytes:      *docs.MaxBytes,
			CacheTTL:      docs.CacheTTL,
			CacheEntries:  *docs.CacheEntries,
			MaxConcurrent: *docs.MaxConcurrent,
		}))
	} else {
		logger.Info("OAuth client metadata documents are off: only the built-in client can connect")
	}
	opts.Service = oauthdomain.NewService(s, clients, apitokens.NewScopeResolver(s), rec, oauthdomain.Config{
		Issuer:       addrs.Issuer,
		Resource:     addrs.Resource,
		AccessTTL:    cfg.MCP.OAuth.AccessTokenTTL,
		RefreshTTL:   cfg.MCP.OAuth.RefreshTokenTTL,
		ManageMaxTTL: cfg.MCP.OAuth.ManageMaxTTL,
	})
	return oauthhandler.NewHandler(opts), opts.Service
}
