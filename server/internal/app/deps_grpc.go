package app

import (
	"context"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/auth"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	"github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/domain/sources"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
	"github.com/iamtelescope/telescope/internal/grpcapi"
	"github.com/iamtelescope/telescope/internal/store"
)

type grpcServices struct {
	users           usersdomain.Service
	rbac            rbacdomain.Service
	roles           rolesdomain.Service
	connections     connections.Service
	sources         sources.Service
	savedViews      savedviews.Service
	serviceAccounts sadomain.Service
	tokens          tokensdomain.Service
	tester          servicesdomain.Service
	limits          guardrails.Service
	settings        settingsdomain.Service
	oauth           oauthdomain.Service
}

func buildGRPCServer(cfg config.Config, s store.Store, svc grpcServices, logger *slog.Logger) (*grpcapi.Server, error) {
	addr := cfg.GRPC.ListenAddr()
	if addr == "" {
		return nil, nil
	}
	addrs, _ := cfg.OAuthAddresses()
	resource := addrs.GRPCResource
	return grpcapi.New(grpcapi.Options{
		Addr:     addr,
		CertFile: cfg.GRPC.TLS.CertFile,
		KeyFile:  cfg.GRPC.TLS.KeyFile,
		Authenticate: func(ctx context.Context, token string) (context.Context, error) {
			if common.IsOAuthAccessTokenFormat(token) {
				if resource == "" {
					return ctx, auth.ErrTokenAudience
				}
				return auth.AuthenticateOAuthToken(ctx, s, logger, token, resource)
			}
			return auth.AuthenticateAPIToken(ctx, s, logger, token)
		},
		OAuthGrants: svc.oauth,
		Users:       svc.users,
		RBAC:        svc.rbac,
		Roles:       svc.roles,
		Connections: svc.connections,
		Sources:     svc.sources,
		SavedViews:  svc.savedViews,
		Query:       querydomain.NewService(svc.sources, svc.savedViews),
		Tail: querydomain.NewTailService(svc.sources, svc.savedViews, svc.limits, querydomain.TailConfig{
			MaxDuration:  cfg.Tail.MaxDuration,
			PollInterval: cfg.Tail.PollInterval,
			Lookback:     cfg.Tail.LookbackWindow(),
			Heartbeat:    cfg.Tail.Heartbeat,
			Recheck:      cfg.Tail.Recheck,
		}),
		Recheck: func(ctx context.Context, info common.UserInfo) (*common.UserInfo, error) {
			return auth.RecheckToken(ctx, s, info, resource)
		},
		ServiceAccounts: svc.serviceAccounts,
		Tokens:          svc.tokens,
		Tester:          svc.tester,
		Limits:          svc.limits,
		Settings:        svc.settings,
		AuditLog:        auditlog.NewService(s),
		TrustedProxies:  cfg.HTTP.TrustedProxies,
		Logger:          logger,
	})
}
