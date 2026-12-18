package app

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/datasources"
	"github.com/iamtelescope/telescope/internal/domain/datasources/clickhouse"
	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
	k8s "github.com/iamtelescope/telescope/internal/domain/datasources/kubernetes"
	"github.com/iamtelescope/telescope/internal/domain/datasources/starrocks"
	"github.com/iamtelescope/telescope/internal/observability"
	"github.com/iamtelescope/telescope/internal/store"
)

type Runtime struct {
	Config   config.Config
	Logger   *slog.Logger
	Store    store.Store
	Cipher   *crypto.Cipher
	Secrets  *connections.Secrets
	Workers  *background.Registry
	shutdown func(context.Context) error
}

func NewRuntime(ctx context.Context, cfg config.Config, logger *slog.Logger) (*Runtime, error) {
	otelShutdown, err := observability.Setup(ctx)
	if err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	if observability.Enabled() {
		var attrs []slog.Attr
		if ep := observability.Endpoint(); ep != "" {
			attrs = append(attrs, slog.String("endpoint", ep))
		}
		logger.LogAttrs(ctx, slog.LevelInfo, "otel tracing enabled", attrs...)
	}

	cipher, keyID, err := BuildCipher(ctx, cfg)
	if err != nil {
		shutdownOTel(ctx, otelShutdown, logger)
		return nil, err
	}
	cipherProvider, err := cipher.Provider()
	if err != nil {
		shutdownOTel(ctx, otelShutdown, logger)
		return nil, err
	}
	logger.LogAttrs(ctx, slog.LevelInfo, "encryption initialized",
		slog.String("provider", cipherProvider),
		slog.String("key_id", keyID),
	)

	initCtx, cancel := context.WithTimeout(ctx, storeInitTimeout)
	defer cancel()

	s, err := openStore(initCtx, cfg)
	if err != nil {
		shutdownOTel(ctx, otelShutdown, logger)
		return nil, err
	}

	rt := &Runtime{
		Config:   cfg,
		Logger:   logger,
		Store:    s,
		Cipher:   cipher,
		Secrets:  connections.NewSecrets(cipher),
		Workers:  background.NewRegistry(),
		shutdown: otelShutdown,
	}
	registerWorkers(rt)

	// Reading collected Kubernetes metadata belongs to any process that has a
	// store, not to whichever one happens to also collect. It used to be
	// installed as a side effect of building the in-process poller, so
	// `mode: external` -- the deployment the documentation describes, where a
	// separate worker writes and `serve` reads -- started with no reader at
	// all: scope discovery answered "metadata cache is not available" over a
	// database already full of rows, and collecting elsewhere could not repair
	// it. `disabled` could not inspect previously collected data either.
	//
	// Installed here rather than in NewApplication because the standalone
	// worker command builds a Runtime without one.
	k8s.SetMetadataCache(s)
	kubeconfig.SetPolicy(kubeconfig.Policy{
		Enabled:      cfg.Datasources.Kubernetes.Kubeconfig.IsEnabled(),
		AllowedPaths: cfg.Datasources.Kubernetes.Kubeconfig.AllowedPaths,
	})
	clickhouse.SetPool(sourcePool(cfg.Datasources.ClickHouse.Pool))
	clickhouse.SetLogQueries(cfg.Datasources.ClickHouse.LogQueries)
	if cfg.Datasources.ClickHouse.LogQueries {
		logger.LogAttrs(ctx, slog.LevelWarn, "the SQL of clickhouse queries is written to this log, with the values that users search for",
			slog.String("setting", "datasources.clickhouse.log_queries"))
	}
	starrocks.SetPool(sourcePool(cfg.Datasources.StarRocks.Pool))
	logger.LogAttrs(ctx, slog.LevelInfo, "kubernetes kubeconfig mode",
		slog.Bool("enabled", cfg.Datasources.Kubernetes.Kubeconfig.IsEnabled()),
		slog.Any("allowed_paths", cfg.Datasources.Kubernetes.Kubeconfig.AllowedPaths),
	)

	return rt, nil
}

func sourcePool(p config.SourcePoolConfig) datasources.PoolSettings {
	return datasources.PoolSettings{MaxOpenConns: p.MaxOpenConns, MaxIdleConns: p.MaxIdleConns, IdleTimeout: p.IdleTimeout}
}

func (r *Runtime) inProcessWorkers() []background.Worker {
	var out []background.Worker
	for _, name := range r.Workers.Names() {
		cfg, ok := WorkerConfigFor(r.Config, name)
		if !ok || !cfg.RunsInProcess() {
			continue
		}
		w, err := r.Workers.Build(name)
		if err != nil {
			r.Logger.LogAttrs(context.Background(), slog.LevelError, "background worker build failed",
				slog.String("worker", name), slog.String("error", err.Error()))
			continue
		}
		out = append(out, w)
	}
	return out
}

func (r *Runtime) Close() {
	r.Store.Close()
	shutdownOTel(context.Background(), r.shutdown, r.Logger)
}
