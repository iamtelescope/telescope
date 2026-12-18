package main

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/domain/serviceaccounts"
)

func newServiceAccountCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "service-account",
		Short: "Manage service accounts",
	}
	cmd.AddCommand(newServiceAccountTokenCmd())
	return cmd
}

func newServiceAccountTokenCmd() *cobra.Command {
	var (
		configPath string
		role       string
	)

	cmd := &cobra.Command{
		Use:   "token <slug>",
		Short: "Print a new token of a service account, making the account if it is missing",
		Long: "Make a new full-access token of the service account <slug> and print it on standard output, " +
			"and nothing else. The account is made if it does not exist, and the global role given with " +
			"--role is bound to it if it is not yet. Works straight against the database with no login, " +
			"so it is how a new Telescope gets its first API token without the UI.\n\n" +
			"Every run makes one more token; the earlier ones keep working until they are revoked.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := strings.TrimSpace(args[0])
			if strings.TrimSpace(role) == "" {
				return errors.New("--role is required")
			}

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			token, err := serviceaccounts.TokenBySystem(ctx, s, cliRecorder(cfg), slug, strings.TrimSpace(role), "telescope service-account token")
			switch {
			case errors.Is(err, serviceaccounts.ErrSlugTaken):
				return fmt.Errorf("%q is the name of a user, not of a service account", slug)
			case errors.Is(err, serviceaccounts.ErrDisabled):
				return fmt.Errorf("service account %q is disabled", slug)
			case err != nil:
				return fmt.Errorf("service account token: %w", err)
			}

			fmt.Fprintln(os.Stdout, token.Secret)
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	cmd.Flags().StringVar(&role, "role", "", "Global role of the account, for example tlsc-admin")
	return cmd
}
