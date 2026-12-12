package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/app"
	"github.com/iamtelescope/telescope/internal/config"
	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/store"
)

const oldKeyEnv = "TELESCOPE_OLD_ENCRYPTION_KEY"

func newSecretsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "secrets",
		Short: "Helpers for the secret material Telescope needs",
	}
	cmd.AddCommand(newSecretsGenerateKeyCmd())
	cmd.AddCommand(newSecretsRotateCmd())
	return cmd
}

func newSecretsRotateCmd() *cobra.Command {
	var (
		configPath string
		dryRun     bool
	)

	cmd := &cobra.Command{
		Use:   "rotate",
		Short: "Re-encrypt every stored secret with a new encryption key",
		Long: fmt.Sprintf("Re-encrypt every stored secret with a new encryption key.\n\n"+
			"Use this when a key is compromised or on a scheduled rotation. Put the NEW key in the\n"+
			"config as usual (encryption.local.key, normally TELESCOPE_ENCRYPTION_KEY) and supply the\n"+
			"OLD key in %s, then run this command with the server stopped.\n\n"+
			"Rows already encrypted with the new key are skipped, so the command is safe to re-run\n"+
			"and resumes where it left off if it is interrupted. Each row is written independently.\n\n"+
			"Once it reports every row rotated, the old key can be destroyed.", oldKeyEnv),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSecretsRotate(cmd, configPath, dryRun)
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Path to config YAML (defaults to $TELESCOPE_CONFIG_FILE)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Report what would be re-encrypted without writing anything")
	return cmd
}

func runSecretsRotate(cmd *cobra.Command, configPath string, dryRun bool) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("config load: %w", err)
	}
	if cfg.Encryption.Provider != crypto.ProviderLocal {
		return fmt.Errorf("secrets rotate currently supports only the %q provider, config has %q",
			crypto.ProviderLocal, cfg.Encryption.Provider)
	}

	oldKey := os.Getenv(oldKeyEnv)
	if oldKey == "" {
		return fmt.Errorf("%s is required: it must hold the key the data is currently encrypted with, "+
			"while the config holds the new key", oldKeyEnv)
	}

	newCipher, newKeyID, err := app.BuildCipher(ctx, cfg)
	if err != nil {
		return err
	}
	oldWrapper, err := crypto.NewLocalKeyWrapper(oldKey)
	if err != nil {
		return fmt.Errorf("%s: %w", oldKeyEnv, err)
	}
	if oldWrapper.KeyID() == newKeyID {
		return errors.New("the old and new keys are identical; nothing to rotate")
	}
	oldCipher, err := crypto.NewCipher(oldWrapper)
	if err != nil {
		return err
	}

	s, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer s.Close()

	rows, err := s.ListConnections(ctx)
	if err != nil {
		return fmt.Errorf("list connections: %w", err)
	}

	rec := cliRecorder(cfg)
	newSecrets := connections.NewSecrets(newCipher)
	oldSecrets := connections.NewSecrets(oldCipher)

	var rotated, skipped, failed int
	for _, row := range rows {
		column, changed, err := newSecrets.Rewrap(ctx, row, oldSecrets)
		if err != nil {
			failed++
			fmt.Fprintf(out, "connection %d (%s): FAILED — decrypts with neither key: %v\n", row.ID, row.Name, err)
			continue
		}
		if !changed {
			skipped++
			continue
		}
		if dryRun {
			rotated++
			fmt.Fprintf(out, "connection %d (%s): would re-encrypt\n", row.ID, row.Name)
			continue
		}
		if err := audit.InTx(ctx, s, func(tx store.Store) error {
			if err := tx.UpdateConnectionSecrets(ctx, row.ID, column); err != nil {
				return err
			}
			_, err := rec.Record(ctx, tx, audit.Event{
				Action: audit.ConnectionSecretsReencrypt, Reason: "telescope secrets rotate", Actor: audit.SystemActor(),
				Target: audit.TargetOf(audit.TargetConnection, row.ID, row.Slug), Details: map[string]any{"key_id": newKeyID},
			})
			return err
		}); err != nil {
			failed++
			fmt.Fprintf(out, "connection %d (%s): FAILED — write: %v\n", row.ID, row.Name, err)
			continue
		}
		rotated++
		fmt.Fprintf(out, "connection %d (%s): re-encrypted\n", row.ID, row.Name)
	}

	verb := "re-encrypted"
	if dryRun {
		verb = "would re-encrypt"
	}
	fmt.Fprintf(out, "\n%s %d connection(s); %d already on the new key; %d failed\n", verb, rotated, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("%d connection(s) could not be rotated; the old key is still required", failed)
	}
	if !dryRun && rotated > 0 {
		fmt.Fprintf(out, "the old key is no longer needed and can be destroyed\n")
	}
	return nil
}

func newSecretsGenerateKeyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "generate-key",
		Short: fmt.Sprintf("Print a new base64-encoded %d-byte encryption key for encryption.local.key", crypto.KeyLen),
		Long: fmt.Sprintf("Print a new base64-encoded %d-byte encryption key.\n\n"+
			"Store the value in the TELESCOPE_ENCRYPTION_KEY environment variable and reference it from\n"+
			"the config file:\n\n"+
			"encryption:\n  provider: local\n  local:\n    key: !env TELESCOPE_ENCRYPTION_KEY\n\n"+
			"Losing the key makes every value encrypted with it unrecoverable.", crypto.KeyLen),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			key, err := crypto.GenerateKey()
			if err != nil {
				return err
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), key); err != nil {
				return fmt.Errorf("could not write the generated key: %w", err)
			}
			return nil
		},
	}
}
