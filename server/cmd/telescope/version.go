package main

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/version"
)

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the build this binary was made from",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "telescope %s\ncommit %s\n", version.Version, version.Commit)
			return nil
		},
	}
}
