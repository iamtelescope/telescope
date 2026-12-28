package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/internal/auth"
	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/auditlog"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/guardrails"
	querydomain "github.com/iamtelescope/telescope/internal/domain/query"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	rolesdomain "github.com/iamtelescope/telescope/internal/domain/roles"
	settingsdomain "github.com/iamtelescope/telescope/internal/domain/settings"
	"github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/grpcapi"
	"github.com/iamtelescope/telescope/internal/mcpapi/tools"
	"github.com/iamtelescope/telescope/internal/observability"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/version"
	"github.com/iamtelescope/telescope/internal/web"
	audithandler "github.com/iamtelescope/telescope/internal/web/handlers/audit"
	guardrailshandler "github.com/iamtelescope/telescope/internal/web/handlers/guardrails"
	svhandler "github.com/iamtelescope/telescope/internal/web/handlers/savedviews"
	settingshandler "github.com/iamtelescope/telescope/internal/web/handlers/settings"
	"github.com/iamtelescope/telescope/internal/web/ui"
)

const (
	storeInitTimeout = 10 * time.Second

	otelShutdownTimeout = 10 * time.Second

	httpReadHeaderTimeout = 5 * time.Second
	httpReadTimeout       = 30 * time.Second
	httpWriteTimeout      = 60 * time.Second
	httpIdleTimeout       = 120 * time.Second
	httpMaxHeaderBytes    = 1 << 20
)

type Application struct {
	runtime *Runtime
	store   store.Store
	cipher  *crypto.Cipher
	server  *http.Server
	grpc    *grpcapi.Server
	ops     *observability.OpsServer
	ready   *common.Readiness
	logger  *slog.Logger
	runDone chan struct{}

	inProcess     []background.Worker
	workersStop   context.CancelFunc
	k8sPollerDone chan struct{}
}

func NewApplication(ctx context.Context, cfg config.Config, logger *slog.Logger) (*Application, error) {
	for _, old := range slices.Sorted(maps.Keys(cfg.DeprecatedKeys())) {
		logger.Warn("a deprecated config key is set; it stops working in 2.0", "key", old, "use", cfg.DeprecatedKeys()[old])
	}
	rt, err := NewRuntime(ctx, cfg, logger)
	if err != nil {
		return nil, err
	}
	s := rt.Store

	auditRec := audit.NewRecorder(audit.PrivacyFrom(cfg.Privacy), cfg.Audit.Log, logger)
	if err := prepareAuthProviders(ctx, cfg, s, auditRec, logger); err != nil {
		rt.Close()
		return nil, err
	}

	uiHandler, err := ui.NewHandler(logger)
	if err != nil {
		rt.Close()
		return nil, fmt.Errorf("ui handler: %w", err)
	}

	authHandler, err := auth.NewHandler(s, auditRec, logger, cookieConfig(cfg))
	if err != nil {
		rt.Close()
		return nil, fmt.Errorf("auth handler: %w", err)
	}
	limiterKey, err := rt.Cipher.DeriveKey("login-limiter")
	if err != nil {
		rt.Close()
		return nil, fmt.Errorf("login limiter key: %w", err)
	}
	authHandler.SetLimiterKey(limiterKey)

	authHandler.SetProviderUX(
		cfg.Auth.Providers.GitHub.Enabled,
		oidcLoginProviders(cfg),
		cfg.Auth.ForceAuthProvider,
	)

	authHandler.SetLocalLoginPath(cfg.Auth.LocalLoginPath)
	authHandler.SetPublicBaseURL(cfg.HTTP.PublicBaseURL)
	authHandler.SetCSRFTrustedOrigins(cfg.HTTP.CSRFTrustedOrigins)

	if cfg.Auth.ForceAuthProvider != "" {
		authHandler.SetAllowedLocalUsers(cfg.Auth.AllowedLocalUsers)
	}

	basePath := cfg.BasePath()
	authHandler.SetBasePath(basePath)
	uiHandler.SetBasePath(basePath)
	uiHandler.SetCSRFCookie(cookieConfig(cfg).CSRFCookie())
	if basePath != "" {
		logger.Info("serving under a URL prefix", "base_path", basePath,
			"note", "the reverse proxy must strip this prefix before forwarding")
	}

	usersSvc := buildUsersService(s, auditRec)
	usersHandler := buildUsersHandler(usersSvc, s)
	rbacSvc := rbacdomain.NewService(s, auditRec, oidcMappedGroups(cfg)...)
	rolesSvc := rolesdomain.NewService(s, auditRec)
	rbacHandler := buildRBACHandler(rbacSvc, rolesSvc)
	configHandler := buildConfigHandler(cfg)
	configHandler.SetBasePath(basePath)
	apiTokensHandler, serviceAccountsHandler, tokensSvc, serviceAccountsSvc := buildAPITokensHandlers(s, auditRec)
	secrets := rt.Secrets
	servicesSvc := buildServicesService(s, secrets, auditRec)
	connectionsSvc := connections.NewService(s, secrets, auditRec)
	limitsSvc := guardrails.NewService(s, auditRec, guardrails.WithMCPLogConfig(guardrails.MCPLogConfig{
		DefaultRows:  *cfg.MCP.Logs.DefaultRows,
		MaxRows:      *cfg.MCP.Logs.MaxRows,
		DefaultBytes: *cfg.MCP.Logs.DefaultBytes,
		MaxBytes:     *cfg.MCP.Logs.MaxBytes,
	}))
	settingsSvc := settingsdomain.NewService(s, auditRec)
	sourcesSvc := sources.NewService(s, secrets, limitsSvc, auditRec)
	connectionsHandler := buildConnectionsHandler(connectionsSvc, servicesSvc)
	savedViewsSvc := buildSavedViewsService(cfg, s, auditRec)
	querySvc := querydomain.NewService(sourcesSvc, savedViewsSvc)
	sourcesHandler := buildSourcesHandler(sourcesSvc, querySvc)
	savedViewsHandler := svhandler.NewHandler(savedViewsSvc)
	servicesHandler := buildServicesHandler(servicesSvc)
	githubHandler := buildGitHubHandler(cfg, s, auditRec, logger, authHandler.RenderProviderError)
	oidcHandlers := buildOIDCHandlers(cfg, s, auditRec, logger, authHandler.RenderProviderError)

	oauthHandler, oauthSvc := buildOAuthHandler(cfg, s, auditRec, limiterKey, logger)
	mcpTools := tools.Deps{
		Users: usersSvc, Sources: sourcesSvc, Connections: connectionsSvc, Services: servicesSvc, SavedViews: savedViewsSvc,
		Guardrails: limitsSvc, Tokens: tokensSvc, RBAC: rbacSvc, Roles: rolesSvc, Accounts: serviceAccountsSvc,
		Settings: settingsSvc, Audit: auditlog.NewService(s), Query: querySvc, PublicURL: cfg.HTTP.PublicBaseURL,
		Version: version.Version, Commit: version.Commit,
	}
	if oauthSvc != nil {
		mcpTools.OAuth = oauthSvc
	}

	mcpHandler := buildMCPHandler(cfg, s, settingsSvc, limitsSvc, mcpTools, logger)

	readiness := common.NewReadiness(s)
	engine := web.NewRouter(logger, basePath, cfg.HTTP.TrustedProxies, readiness, authHandler, githubHandler, oidcHandlers, uiHandler, usersHandler, rbacHandler, configHandler, apiTokensHandler, connectionsHandler, sourcesHandler, savedViewsHandler, servicesHandler, serviceAccountsHandler, guardrailshandler.NewHandler(limitsSvc), audithandler.NewHandler(auditlog.NewService(s)), settingshandler.NewHandler(settingsSvc), oauthHandler, mcpHandler)
	server := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           web.FrameAncestors(cfg.HTTP.FrameAncestors, engine),
		ReadHeaderTimeout: httpReadHeaderTimeout,
		ReadTimeout:       httpReadTimeout,
		WriteTimeout:      httpWriteTimeout,
		IdleTimeout:       httpIdleTimeout,
		MaxHeaderBytes:    httpMaxHeaderBytes,
	}

	grpcServer, err := buildGRPCServer(cfg, s, grpcServices{
		users:           usersSvc,
		rbac:            rbacSvc,
		roles:           rolesSvc,
		connections:     connectionsSvc,
		sources:         sourcesSvc,
		limits:          limitsSvc,
		settings:        settingsSvc,
		savedViews:      savedViewsSvc,
		serviceAccounts: serviceAccountsSvc,
		tokens:          tokensSvc,
		tester:          servicesSvc,
		oauth:           oauthSvc,
	}, logger)
	if err != nil {
		rt.Close()
		return nil, err
	}

	ops, err := observability.ListenOps(cfg.Ops.Addr)
	if err != nil {
		if grpcServer != nil {
			grpcServer.Shutdown(ctx)
		}
		rt.Close()
		return nil, err
	}

	return &Application{
		runtime:       rt,
		store:         s,
		cipher:        rt.Cipher,
		server:        server,
		grpc:          grpcServer,
		ops:           ops,
		ready:         readiness,
		logger:        logger,
		runDone:       make(chan struct{}),
		k8sPollerDone: make(chan struct{}),
	}, nil
}

func oidcMappedGroups(cfg config.Config) []rbacdomain.MappedGroup {
	var out []rbacdomain.MappedGroup
	for _, p := range cfg.Auth.Providers.OIDC {
		for _, slug := range p.GroupMapping {
			m := rbacdomain.MappedGroup{Slug: slug, Provider: p.ProviderName()}
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

func prepareAuthProviders(ctx context.Context, cfg config.Config, s store.Store, rec *audit.Recorder, logger *slog.Logger) error {
	slugs := map[string]string{}
	if p := cfg.Auth.Providers.GitHub; p.Enabled {
		slugs["github"] = p.DefaultGroup
	}
	mapped := map[string][]string{}
	for _, p := range cfg.Auth.Providers.OIDC {
		slugs[p.ProviderName()] = p.DefaultGroup
		for _, slug := range p.GroupMapping {
			if !slices.Contains(mapped[p.ProviderName()], slug) {
				mapped[p.ProviderName()] = append(mapped[p.ProviderName()], slug)
			}
		}
		slices.Sort(mapped[p.ProviderName()])
	}
	c, cancel := context.WithTimeout(ctx, storeInitTimeout)
	defer cancel()
	if err := auth.EnsureDefaultGroups(c, s, rec, logger, slugs); err != nil {
		return err
	}
	if err := auth.EnsureMappedGroups(c, s, rec, logger, mapped); err != nil {
		return err
	}
	issuers := make(map[string]string, len(cfg.Auth.Providers.OIDC))
	for _, p := range cfg.Auth.Providers.OIDC {
		issuers[p.Slug] = p.IssuerURL
	}
	return oidcauth.BindIssuers(c, s, rec, issuers)
}

func cookieConfig(cfg config.Config) auth.CookieConfig {
	return auth.CookieConfig{
		Secure:   cfg.HTTP.SecureCookies(),
		BasePath: cfg.BasePath(),
	}
}

func shutdownOTel(ctx context.Context, fn func(context.Context) error, logger *slog.Logger) {
	if fn == nil {
		return
	}
	c, cancel := context.WithTimeout(ctx, otelShutdownTimeout)
	defer cancel()
	if err := fn(c); err != nil {
		logger.LogAttrs(ctx, slog.LevelWarn, "otel shutdown",
			slog.String("error", err.Error()),
		)
	}
}

func BuildCipher(ctx context.Context, cfg config.Config) (*crypto.Cipher, string, error) {
	var (
		wrapper crypto.KeyWrapper
		keyID   string
	)

	switch cfg.Encryption.Provider {
	case crypto.ProviderLocal:
		local, err := crypto.NewLocalKeyWrapper(cfg.Encryption.Local.Key.RevealString())
		if err != nil {
			return nil, "", fmt.Errorf("encryption.local.key: %w", err)
		}
		wrapper, keyID = local, local.KeyID()
	default:
		return nil, "", fmt.Errorf("encryption.provider %q is not supported (supported providers: %s)",
			cfg.Encryption.Provider, strings.Join(crypto.Providers(), ", "))
	}

	c, err := crypto.NewCipher(wrapper)
	if err != nil {
		return nil, "", err
	}
	if err := crypto.Canary(ctx, c); err != nil {
		return nil, "", err
	}
	return c, keyID, nil
}

func openStore(ctx context.Context, cfg config.Config) (store.Store, error) {
	password := os.Getenv("TELESCOPE_DB_PASSWORD")
	if password == "" {
		return nil, errors.New("TELESCOPE_DB_PASSWORD is required")
	}
	s, err := pgstore.OpenWith(ctx, cfg.BuildDSN(password), pgstore.Options{MaxConns: cfg.Database.Pool.MaxConns})
	if err != nil {
		return nil, fmt.Errorf("postgres store: %w", err)
	}
	observability.ExportPoolMetrics(s.Pool())
	return s, nil
}

func (a *Application) Run() error {
	a.logger.LogAttrs(context.Background(), slog.LevelInfo, "server started",
		slog.String("addr", a.server.Addr),
		slog.String("version", version.Version),
		slog.String("commit", version.Commit),
	)

	workerCtx, cancel := context.WithCancel(context.Background())
	a.workersStop = cancel
	a.inProcess = a.runtime.inProcessWorkers()

	var wg sync.WaitGroup
	for _, w := range a.inProcess {
		a.logger.LogAttrs(workerCtx, slog.LevelInfo, "background worker started",
			slog.String("worker", w.Name()))
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := w.Run(workerCtx); err != nil {
				a.logger.LogAttrs(workerCtx, slog.LevelError, "background worker failed",
					slog.String("worker", w.Name()), slog.String("error", err.Error()))
			}
		}()
	}
	go func() {
		wg.Wait()
		close(a.k8sPollerDone)
	}()

	if a.grpc != nil {
		a.logger.LogAttrs(context.Background(), slog.LevelInfo, "grpc server started",
			slog.String("addr", a.grpc.Addr()),
			slog.Bool("tls", a.grpc.TLS()),
		)
		go func() {
			if err := a.grpc.Serve(); err != nil {
				a.logger.LogAttrs(context.Background(), slog.LevelError, "grpc server failed",
					slog.String("error", err.Error()))
			}
		}()
	} else {
		a.logger.Info("grpc server disabled", "reason", "grpc.addr is empty")
	}

	if a.ops != nil {
		a.logger.LogAttrs(context.Background(), slog.LevelInfo, "ops server started", slog.String("addr", a.ops.Addr()))
		go func() {
			if err := a.ops.Serve(); err != nil {
				a.logger.LogAttrs(context.Background(), slog.LevelError, "ops server failed", slog.String("error", err.Error()))
			}
		}()
	} else {
		a.logger.Info("ops server disabled", "reason", "ops.addr is empty")
	}

	defer close(a.runDone)
	return a.server.ListenAndServe()
}

func (a *Application) Drain() {
	a.ready.Drain()
	if a.grpc != nil {
		a.grpc.Drain()
	}
}

func (a *Application) Shutdown(ctx context.Context) error {
	grpcDone := make(chan struct{})
	go func() {
		defer close(grpcDone)
		if a.grpc != nil {
			a.grpc.Shutdown(ctx)
		}
	}()
	err := a.server.Shutdown(ctx)
	<-grpcDone
	if opsErr := a.ops.Shutdown(ctx); err == nil {
		err = opsErr
	}

	if a.workersStop != nil {
		a.workersStop()
		select {
		case <-a.k8sPollerDone:
		case <-ctx.Done():
			a.logger.Warn("background workers did not stop before the shutdown deadline")
		}
	}

	<-a.runDone
	return err
}

func (a *Application) Close() {
	a.runtime.Close()
}
