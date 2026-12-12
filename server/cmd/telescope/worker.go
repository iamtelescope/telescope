package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/app"
	"github.com/iamtelescope/telescope/internal/background"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/observability"
)

func newWorkerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "worker",
		Short: "Run a background worker outside the HTTP server",
	}
	cmd.AddCommand(newWorkerRunCmd())
	cmd.AddCommand(newWorkerListCmd())
	return cmd
}

func newWorkerRunCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "run <worker>",
		Short: "Run one background worker until interrupted",
		Long: "Run one background worker in this process.\n\n" +
			"The name is required: there is no form that starts everything enabled, " +
			"because one process per worker is what lets each have its own resources " +
			"and its own restarts.\n\n" +
			"The worker starts whatever its `mode` says, except `disabled` -- an " +
			"explicit command beats the config file, or a worker set to `external` " +
			"could never be started by the external process the setting describes.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			logger := newLogger()

			cfg, err := config.Load(configPath)
			if err != nil {
				logger.Error("config load failed", slog.String("error", err.Error()))
				return err
			}
			logger = configuredLogger(cfg.Log)

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			rt, err := app.NewRuntime(ctx, cfg, logger)
			if err != nil {
				logger.Error("runtime init failed", slog.String("error", err.Error()))
				return err
			}
			defer rt.Close()

			if wcfg, ok := app.WorkerConfigFor(cfg, name); ok && wcfg.Disabled() {
				return fmt.Errorf("worker %q is disabled in the config; set its mode to %q or %q to run it",
					name, config.WorkerModeExternal, config.WorkerModeInProcess)
			}

			worker, err := rt.Workers.Build(name)
			if err != nil {
				return err
			}

			ops, err := observability.ListenOps(cfg.Ops.Addr)
			if err != nil {
				return err
			}
			if ops != nil {
				go func() {
					if err := ops.Serve(); err != nil {
						logger.LogAttrs(context.Background(), slog.LevelError, "ops server failed", slog.String("error", err.Error()))
					}
				}()
				defer func() {
					stopCtx, cancel := context.WithTimeout(context.Background(), opsShutdownTimeout)
					defer cancel()
					_ = ops.Shutdown(stopCtx)
				}()
			}

			logger.LogAttrs(ctx, slog.LevelInfo, "background worker started",
				slog.String("worker", worker.Name()),
				slog.String("instance", background.InstanceID),
				slog.Bool("ops", ops != nil),
			)

			err = worker.Run(ctx)
			logger.LogAttrs(context.Background(), slog.LevelInfo, "background worker stopped",
				slog.String("worker", worker.Name()))
			return err
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "path to the config file (defaults to TELESCOPE_CONFIG_FILE)")
	return cmd
}

const opsShutdownTimeout = 5 * time.Second

func newWorkerListCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List background workers and how they are configured to run",
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.Load(configPath)
			if err != nil {
				return err
			}
			for _, name := range app.WorkerNames() {
				mode := "unconfigured"
				if wcfg, ok := app.WorkerConfigFor(cfg, name); ok {
					mode = wcfg.Mode
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\n", name, mode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "path to the config file (defaults to TELESCOPE_CONFIG_FILE)")
	return cmd
}
