package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	oidcauth "github.com/iamtelescope/telescope/internal/auth/oidc"
	"github.com/iamtelescope/telescope/internal/config"
)

func newAuthCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Manage the sign-in providers",
	}
	cmd.AddCommand(newAuthRebindIssuerCmd())
	return cmd
}

func newAuthRebindIssuerCmd() *cobra.Command {
	var configPath string

	cmd := &cobra.Command{
		Use:   "rebind-issuer <slug>",
		Short: "Give the accounts of an OIDC provider to the issuer_url of the config",
		Long: "The accounts of an OIDC provider are bound to the issuer they were created with: " +
			"a sub is unique only within one issuer. The server does not start when issuer_url of an " +
			"entry changes. Run this command only when the new issuer knows the same people under the " +
			"same sub, for example a move of the same tenant to a new address: each account then belongs " +
			"to whoever has its sub at the new issuer. For a provider with other people, give the entry " +
			"a new slug instead.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := args[0]

			cfg, err := config.Load(configPath)
			if err != nil {
				return fmt.Errorf("config load: %w", err)
			}
			issuer := ""
			for _, p := range cfg.Auth.Providers.OIDC {
				if p.Slug == slug {
					issuer = p.IssuerURL
				}
			}
			if issuer == "" {
				return fmt.Errorf("auth.providers.oidc has no entry with the slug %q", slug)
			}

			ctx := cmd.Context()
			s, err := openStore(ctx, cfg)
			if err != nil {
				return err
			}
			defer s.Close()

			old, err := oidcauth.RebindIssuer(ctx, s, cliRecorder(cfg), slug, issuer, "telescope auth rebind-issuer")
			if err != nil {
				return fmt.Errorf("rebind issuer: %w", err)
			}
			switch old {
			case issuer:
				fmt.Fprintf(os.Stdout, "The accounts of %s already belong to %q.\n", oidcauth.ProviderName(slug), issuer)
			case "":
				fmt.Fprintf(os.Stdout, "The accounts of %s belong to %q.\n", oidcauth.ProviderName(slug), issuer)
			default:
				fmt.Fprintf(os.Stdout, "The accounts of %s moved from %q to %q.\n", oidcauth.ProviderName(slug), old, issuer)
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	return cmd
}
