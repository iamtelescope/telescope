package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/internal/version"
)

func main() {
	root := &cobra.Command{
		Use:           "telescope",
		Short:         "Telescope log exploration server",
		Version:       version.String(),
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newServeCmd())
	root.AddCommand(newMigrateCmd())
	root.AddCommand(newUserCmd())
	root.AddCommand(newServiceAccountCmd())
	root.AddCommand(newAuthCmd())
	root.AddCommand(newSecretsCmd())
	root.AddCommand(newConfigCmd())
	root.AddCommand(newWorkerCmd())
	root.AddCommand(newVersionCmd())

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "telescope: "+err.Error())
		os.Exit(1)
	}
}
