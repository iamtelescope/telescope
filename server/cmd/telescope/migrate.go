package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/config"
)

const defaultMigrationsRoot = "migrations"

func newMigrateCmd() *cobra.Command {
	var (
		configPath    string
		migrationsDir string
	)

	cmd := &cobra.Command{
		Use:   "migrate",
		Short: "Run database migrations via goose",
	}
	cmd.PersistentFlags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	cmd.PersistentFlags().StringVar(&migrationsDir, "migrations-dir", "", "Path to migrations directory (defaults to <executable-dir>/../migrations/postgres or ./migrations/postgres)")

	cmd.AddCommand(newMigrateSubCmd("up", "Apply all pending migrations", &configPath, &migrationsDir, goose.UpContext))
	cmd.AddCommand(newMigrateSubCmd("down", "Roll back the most recent migration", &configPath, &migrationsDir, goose.DownContext))
	cmd.AddCommand(newMigrateSubCmd("status", "Print migration status", &configPath, &migrationsDir, goose.StatusContext))

	return cmd
}

type gooseFn func(ctx context.Context, db *sql.DB, dir string, opts ...goose.OptionsFunc) error

func newMigrateSubCmd(name, short string, configPath, migrationsDir *string, fn gooseFn) *cobra.Command {
	return &cobra.Command{
		Use:   name,
		Short: short,
		RunE: func(cmd *cobra.Command, args []string) error {
			logger := newLogger()

			cfg, err := config.Load(*configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}
			logger = configuredLogger(cfg.Log)

			db, err := openMigrationDB(cmd.Context(), cfg)
			if err != nil {
				return err
			}
			defer db.Close()

			if err := goose.SetDialect("postgres"); err != nil {
				return fmt.Errorf("goose.SetDialect: %w", err)
			}

			dir := resolveMigrationsDir(*migrationsDir, logger)
			if err := fn(cmd.Context(), db, dir); err != nil {
				return fmt.Errorf("goose %s: %w", name, err)
			}
			return nil
		},
	}
}

func openMigrationDB(ctx context.Context, cfg config.Config) (*sql.DB, error) {
	password := os.Getenv("TELESCOPE_DB_PASSWORD")
	if password == "" {
		return nil, errors.New("TELESCOPE_DB_PASSWORD is required")
	}
	db, err := sql.Open("pgx", cfg.BuildDSN(password))
	if err != nil {
		return nil, fmt.Errorf("sql.Open(pgx): %w", err)
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("db ping: %w", err)
	}
	return db, nil
}

func resolveMigrationsDir(flag string, logger *slog.Logger) string {
	if flag != "" {
		return flag
	}
	exe, err := os.Executable()
	if err == nil {
		candidate := filepath.Join(filepath.Dir(exe), "..", defaultMigrationsRoot, config.DriverPostgres)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	cwd := filepath.Join(defaultMigrationsRoot, config.DriverPostgres)
	logger.Warn("falling back to CWD-relative migrations dir; pass --migrations-dir to silence",
		slog.String("dir", cwd),
	)
	return cwd
}
