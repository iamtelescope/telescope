package testutil

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"github.com/iamtelescope/telescope/internal/auth"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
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

type GRPC struct {
	Server *grpcapi.Server
	Conn   *grpc.ClientConn
}

func NewGRPC(t testing.TB, s store.Store) *GRPC {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	secrets := NewSecrets(t)
	limitsSvc := guardrails.NewService(s, AuditRecorder())
	sourcesSvc := sources.NewService(s, secrets, limitsSvc, AuditRecorder())
	viewsSvc := savedviews.NewService(s, savedviews.Options{Audit: AuditRecorder()})
	srv, err := grpcapi.New(grpcapi.Options{
		Addr: "127.0.0.1:0",
		Authenticate: func(ctx context.Context, token string) (context.Context, error) {
			return auth.AuthenticateAPIToken(ctx, s, logger, token)
		},
		Users:           usersdomain.NewService(s, AuditRecorder()),
		RBAC:            rbacdomain.NewService(s, AuditRecorder()),
		Roles:           rolesdomain.NewService(s, AuditRecorder()),
		Connections:     connections.NewService(s, secrets, AuditRecorder()),
		Sources:         sourcesSvc,
		SavedViews:      viewsSvc,
		Query:           querydomain.NewService(sourcesSvc, viewsSvc),
		ServiceAccounts: sadomain.NewService(s, tokensdomain.NewService(s, AuditRecorder()), AuditRecorder()),
		Tokens:          tokensdomain.NewService(s, AuditRecorder()),
		Tester:          servicesdomain.NewService(s, secrets, AuditRecorder()),
		Limits:          limitsSvc,
		Settings:        settingsdomain.NewService(s, AuditRecorder()),
		AuditLog:        auditlog.NewService(s),
		Logger:          logger,
	})
	if err != nil {
		t.Fatalf("testutil: grpc server: %v", err)
	}
	go func() { _ = srv.Serve() }()

	conn, err := grpc.NewClient(srv.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("testutil: grpc client: %v", err)
	}
	t.Cleanup(func() {
		_ = conn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(ctx)
	})
	return &GRPC{Server: srv, Conn: conn}
}

func WithBearer(ctx context.Context, token string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

func WithHeader(ctx context.Context, authorization string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", authorization)
}
