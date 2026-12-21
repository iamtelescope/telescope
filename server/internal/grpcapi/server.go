package grpcapi

import (
	"context"
	"crypto/tls"
	"fmt"
	"log/slog"
	"net"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/keepalive"
	"google.golang.org/grpc/reflection"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	guardrailsdomain "github.com/iamtelescope/telescope/internal/domain/guardrails"
	oauthdomain "github.com/iamtelescope/telescope/internal/domain/oauth"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	svdomain "github.com/iamtelescope/telescope/internal/domain/savedviews"
	sadomain "github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
	servicesdomain "github.com/iamtelescope/telescope/internal/domain/services"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
	usersdomain "github.com/iamtelescope/telescope/internal/domain/users"
)

type Authenticate func(ctx context.Context, token string) (context.Context, error)

type Options struct {
	Addr            string
	CertFile        string
	KeyFile         string
	Authenticate    Authenticate
	Users           usersdomain.Service
	RBAC            rbacdomain.Service
	Roles           rolesdomain.Service
	Connections     connsdomain.Service
	Sources         sourcesdomain.Service
	SavedViews      svdomain.Service
	Query           querydomain.Service
	Tail            querydomain.TailService
	Recheck         Recheck
	ServiceAccounts sadomain.Service
	Tokens          tokensdomain.Service
	Tester          servicesdomain.Service
	Limits          guardrailsdomain.Service
	Settings        settingsdomain.Service
	AuditLog        auditlog.Service
	OAuthGrants     oauthdomain.Service
	TrustedProxies  []string
	Logger          *slog.Logger
}

type Server struct {
	srv    *grpc.Server
	health *health.Server
	lis    net.Listener
	tls    bool
	tail   querydomain.TailService
}

const keepaliveMinTime = 20 * time.Second

func New(opts Options) (*Server, error) {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nets := ParseTrustedProxies(opts.TrustedProxies)
	serverOpts := []grpc.ServerOption{
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{
			MinTime:             keepaliveMinTime,
			PermitWithoutStream: true,
		}),
		grpc.ChainUnaryInterceptor(
			metricsUnary(),
			metaUnary(nets),
			logUnary(logger),
			recoverUnary(logger),
			authUnary(opts.Authenticate, logger),
			systemRateUnary(opts.Limits, logger),
		),
		grpc.ChainStreamInterceptor(
			metricsStream(),
			metaStream(nets),
			logStream(logger),
			recoverStream(logger),
			authStream(opts.Authenticate, logger),
			systemRateStream(opts.Limits, logger),
		),
	}
	tlsOn := opts.CertFile != ""
	if tlsOn {
		cert, err := tls.LoadX509KeyPair(opts.CertFile, opts.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("grpc tls: %w", err)
		}
		serverOpts = append(serverOpts, grpc.Creds(credentials.NewTLS(&tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		})))
	}

	srv := grpc.NewServer(serverOpts...)
	hs := health.NewServer()
	healthpb.RegisterHealthServer(srv, hs)
	reflection.Register(srv)
	telescopev1.RegisterIdentityServiceServer(srv, &identityService{users: opts.Users, logger: logger})
	telescopev1.RegisterConnectionServiceServer(srv, &connectionService{conns: opts.Connections, tester: opts.Tester, logger: logger})
	telescopev1.RegisterSourceServiceServer(srv, &sourceService{sources: opts.Sources, logger: logger})
	telescopev1.RegisterSavedViewServiceServer(srv, &savedViewService{views: opts.SavedViews, logger: logger})
	telescopev1.RegisterQueryServiceServer(srv, &queryService{query: opts.Query, tail: opts.Tail, recheck: opts.Recheck, logger: logger})
	telescopev1.RegisterRoleServiceServer(srv, &roleService{rbac: opts.RBAC, roles: opts.Roles, logger: logger})
	telescopev1.RegisterGroupServiceServer(srv, &groupService{rbac: opts.RBAC, logger: logger})
	telescopev1.RegisterUserServiceServer(srv, &userService{rbac: opts.RBAC, users: opts.Users, logger: logger})
	telescopev1.RegisterTokenServiceServer(srv, &tokenService{tokens: opts.Tokens, logger: logger})
	telescopev1.RegisterServiceAccountServiceServer(srv, &serviceAccountService{accounts: opts.ServiceAccounts, logger: logger})
	telescopev1.RegisterGuardrailServiceServer(srv, &guardrailService{limits: opts.Limits, logger: logger})
	telescopev1.RegisterSystemSettingsServiceServer(srv, &systemSettingsService{settings: opts.Settings, logger: logger})
	telescopev1.RegisterAuditServiceServer(srv, &auditService{log: opts.AuditLog, logger: logger})
	telescopev1.RegisterOAuthGrantServiceServer(srv, &oauthGrantService{grants: opts.OAuthGrants, logger: logger})
	telescopev1.RegisterAccessServiceServer(srv, &accessService{
		rbac:            opts.RBAC,
		sources:         opts.Sources,
		connections:     opts.Connections,
		serviceAccounts: opts.ServiceAccounts,
		logger:          logger,
	})

	lis, err := net.Listen("tcp", opts.Addr)
	if err != nil {
		return nil, fmt.Errorf("grpc listen %s: %w", opts.Addr, err)
	}
	return &Server{srv: srv, health: hs, lis: lis, tls: tlsOn, tail: opts.Tail}, nil
}

func (s *Server) Addr() string { return s.lis.Addr().String() }

func (s *Server) TLS() bool { return s.tls }

func (s *Server) ServiceInfo() map[string]grpc.ServiceInfo { return s.srv.GetServiceInfo() }

func (s *Server) Serve() error {
	return s.srv.Serve(s.lis)
}

func (s *Server) Drain() {
	s.health.Shutdown()
}

func (s *Server) Shutdown(ctx context.Context) {
	s.health.Shutdown()
	if s.tail != nil {
		s.tail.Drain()
	}
	done := make(chan struct{})
	go func() {
		s.srv.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
		s.srv.Stop()
		<-done
	}
	_ = s.lis.Close()
}
