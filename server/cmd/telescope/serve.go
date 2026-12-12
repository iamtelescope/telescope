package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/app"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/observability"
)

const shutdownTimeout = 30 * time.Second

func newServeCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP server",
		RunE: func(cmd *cobra.Command, args []string) error {
			logger := newLogger()

			cfg, err := config.Load(configPath)
			if err != nil {
				logger.Error("config load failed", slog.String("error", err.Error()))
				return err
			}
			logger = configuredLogger(cfg.Log)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			application, err := app.NewApplication(ctx, cfg, logger)
			if err != nil {
				logger.Error("application init failed", slog.String("error", err.Error()))
				return err
			}

			defer application.Close()

			runErr := make(chan error, 1)
			go func() {
				if err := application.Run(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					runErr <- err
					return
				}
				runErr <- nil
			}()

			select {
			case err := <-runErr:
				if err != nil {
					logger.Error("server failed", slog.String("error", err.Error()))
					return err
				}
				return nil
			case <-ctx.Done():
				logger.Info("shutdown signal received, draining")
			}

			stop()
			forceExitOnSecondSignal(logger)

			application.Drain()
			if delay := cfg.HTTP.ShutdownDelay; delay > 0 {
				logger.LogAttrs(context.Background(), slog.LevelInfo, "draining: readiness fails, requests are still served",
					slog.String("shutdown_delay", delay.String()))
				time.Sleep(delay)
			}

			shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			if err := application.Shutdown(shutdownCtx); err != nil {
				logger.Error("graceful shutdown failed", slog.String("error", err.Error()))
				return err
			}
			logger.Info("server stopped cleanly")
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	return cmd
}

func forceExitOnSecondSignal(logger *slog.Logger) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-ch
		logger.Warn("second signal received, force-exiting")
		os.Exit(1)
	}()
}

func newLogger() *slog.Logger {
	logger := observability.NewLogger(os.Stdout, slog.LevelInfo, false)
	slog.SetDefault(logger)
	return logger
}

func configuredLogger(cfg config.LogConfig) *slog.Logger {
	logger := observability.NewLogger(os.Stdout, cfg.SlogLevel(), cfg.Format == config.LogFormatText)
	slog.SetDefault(logger)
	return logger
}
