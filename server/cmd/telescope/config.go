package main

import (
	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/config"
)

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Helpers for the config file",
	}
	cmd.AddCommand(newConfigSchemaCmd())
	return cmd
}

func newConfigSchemaCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "schema",
		Short: "Print the JSON Schema of the config file",
		Long: "Print the JSON Schema of the config file: the one this binary checks its config against\n" +
			"before it starts.\n\n" +
			"Save it next to the config and name it in the first line of the file, and an editor with a\n" +
			"YAML language server completes the keys and marks the mistakes:\n\n" +
			"  telescope config schema > config.schema.json\n" +
			"  # yaml-language-server: $schema=./config.schema.json",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := cmd.OutOrStdout().Write(config.SchemaJSON())
			return err
		},
	}
}
