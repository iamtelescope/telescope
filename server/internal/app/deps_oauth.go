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
	opts.GRPCResource = addrs.GRPCResource
	opts.GRPCURL = addrs.GRPCURL
	if addrs.GRPCURL == "" {
		logger.Info("sign-in through the browser is off for telescopectl", "reason", "grpc.public_url is not set")
	}
	if cfg.GRPC.InsecurePublicURL() {
		logger.Warn("grpc.public_url is http:// on a host that is not loopback: every token to the gRPC API goes in the clear",
			"public_url", cfg.GRPC.PublicURL, "note", "grpc.allow_insecure_public_url is for tests, or behind a proxy that you trust")
	}
	clients := oauthdomain.BuiltinClients()
	if docs := cfg.OAuth.ClientDocuments; docs.IsEnabled() {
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
		GRPCResource: addrs.GRPCResource,
		ReuseWindow:  *cfg.OAuth.RefreshReuseWindow,
		AccessTTL:    cfg.OAuth.AccessTokenTTL,
		RefreshTTL:   cfg.OAuth.RefreshTokenTTL,
		ManageMaxTTL: cfg.OAuth.ManageMaxTTL,
		DeviceFlow:   cfg.OAuth.DeviceFlow.Enabled,
		DeviceMaxTTL: cfg.OAuth.DeviceFlow.MaxTTL,
	})
	switch {
	case cfg.OAuth.DeviceFlow.Enabled && addrs.GRPCResource == "":
		logger.Warn("oauth.device_flow.enabled is true, and the device flow stays off", "reason", "grpc.public_url is not set")
	case cfg.OAuth.DeviceFlow.Enabled:
		logger.Warn("the device flow is on: a person who types the code of an attacker gives the attacker their access",
			"max_ttl", cfg.OAuth.DeviceFlow.MaxTTL.String())
	}
	return oauthhandler.NewHandler(opts), opts.Service
}
