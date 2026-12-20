package cmd

import (
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

func (s *State) secretFlags(cmd *cobra.Command, show bool, file string) error {
	switch {
	case show && file != "":
		return errs.Usage("Use --show-secret or --secret-file, not both.")
	case !show && file == "":
		return errs.Usage("The answer holds a secret that the server shows only once: add --secret-file PATH to write it to a file, or --show-secret to print it. Nothing was created.").
			WithNext(s.Command("--secret-file", "secret.txt"))
	case file != "":
		if _, err := os.Lstat(file); err == nil {
			return errs.Usage(fmt.Sprintf("%s already exists; telescopectl does not overwrite a file with a secret. Nothing was created.", file))
		} else if !errors.Is(err, os.ErrNotExist) {
			return errs.Usage(fmt.Sprintf("Cannot use %s: %v. Nothing was created.", file, err))
		}
	}
	return nil
}

func (s *State) machineOutput(cmd *cobra.Command) bool {
	if s.flags.jq != "" {
		return true
	}
	return cmd.Flags().Changed("output") && slices.Contains([]string{output.FormatJSON, output.FormatYAML, output.FormatNDJSON}, s.flags.output)
}

func (s *State) secretResult(cmd *cobra.Command, show bool, file string, resp proto.Message, view *output.View) (output.Result, error) {
	secrets := rpc.Secrets(resp)
	if len(secrets) == 0 {
		rpc.Redact(resp)
		return output.Result{Data: resp, View: view}, nil
	}
	if file != "" {
		if err := writeSecretFile(file, secrets[0]); err != nil {
			rpc.Redact(resp)
			return output.Result{}, errs.New(errs.CodeConfig, "The secret was issued, but could not be written: "+err.Error()+". It cannot be shown again; delete it and issue a new one.", errs.ExitError)
		}
		rpc.Redact(resp)
		data, err := output.Generic(resp)
		if err != nil {
			return output.Result{}, err
		}
		if m, ok := data.(map[string]any); ok {
			m["secret_file"] = file
		}
		v := view
		if v != nil {
			v = &output.View{Columns: append(slices.Clone(v.Columns), output.Column{Header: "Secret file", Path: "secret_file"}), Name: v.Name}
		}
		return output.Result{Data: data, View: v}, nil
	}
	if s.machineOutput(cmd) {
		return output.Result{Data: resp}, nil
	}
	if _, err := fmt.Fprintln(s.Env.Out, secrets[0]); err != nil {
		return output.Result{}, err
	}
	rpc.Redact(resp)
	side := &output.Printer{Out: s.Env.Err, Err: s.Env.Err, Opts: output.Options{Format: output.FormatTable, TTY: s.Env.OutTTY}}
	if err := side.Result(output.Result{Data: resp, View: view}); err != nil {
		return output.Result{}, err
	}
	if s.Env.OutTTY {
		fmt.Fprintln(s.Env.Err, "The secret is shown once; the server cannot show it again.")
	}
	return output.Result{Printed: true}, nil
}
