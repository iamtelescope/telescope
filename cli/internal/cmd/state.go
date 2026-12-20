package cmd

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/agent"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

type Env struct {
	In     io.Reader
	Out    io.Writer
	Err    io.Writer
	Getenv func(string) string
	InTTY  bool
	OutTTY bool
	Argv   []string

	OpenURL    func(string) error
	Hostname   func() (string, error)
	ReadSecret func(prompt string) (string, error)
}

type globals struct {
	output  string
	jq      string
	fields  string
	agent   bool
	noAgent bool
	yes     bool
	context string
	server  string
}

type State struct {
	Env     *Env
	Agent   agent.Detection
	flags   globals
	printer *output.Printer
	started bool
}

const (
	annotationRPC      = "telescope.rpc"
	annotationResource = "telescope.resource"
)

func (s *State) prepare(cmd *cobra.Command) error {
	var flag *bool
	switch {
	case s.flags.agent && s.flags.noAgent:
		return errs.Usage("--agent and --no-agent cannot be used together.")
	case s.flags.agent:
		v := true
		flag = &v
	case s.flags.noAgent:
		v := false
		flag = &v
	}
	s.Agent = agent.Detect(flag, s.Env.Getenv)
	format := s.flags.output
	if !cmd.Flags().Changed("output") {
		format = output.FormatTable
		if s.Agent.Agent {
			format = output.FormatJSON
		}
	}
	if !slices.Contains(output.Formats, format) {
		return errs.Usage(fmt.Sprintf("--output %q is not a format; use one of %s.", format, strings.Join(output.Formats, ", ")))
	}
	if s.flags.jq != "" {
		if _, err := output.CompileJQ(s.flags.jq); err != nil {
			return errs.Usage(err.Error())
		}
	}
	var fields []string
	if s.flags.fields != "" {
		for _, f := range strings.Split(s.flags.fields, ",") {
			if f = strings.TrimSpace(f); f != "" {
				fields = append(fields, f)
			}
		}
	}
	s.printer = &output.Printer{
		Out:  s.Env.Out,
		Err:  s.Env.Err,
		Opts: output.Options{Format: format, JQ: s.flags.jq, Fields: fields, TTY: s.Env.OutTTY},
	}
	return nil
}

func (s *State) Printer() *output.Printer {
	if s.printer != nil {
		return s.printer
	}
	format := output.FormatTable
	switch {
	case slices.Contains(output.Formats, s.flags.output):
		format = s.flags.output
	case agent.Detect(nil, s.Env.Getenv).Agent && !s.flags.noAgent || s.flags.agent:
		format = output.FormatJSON
	}
	s.printer = &output.Printer{Out: s.Env.Out, Err: s.Env.Err, Opts: output.Options{Format: format, TTY: s.Env.OutTTY}}
	return s.printer
}

type RunFunc func(cmd *cobra.Command, args []string) (output.Result, error)

func (s *State) Run(fn RunFunc) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		s.started = true
		res, err := fn(cmd, args)
		if err != nil {
			return err
		}
		return s.Printer().Result(res)
	}
}

func (s *State) Command(extra ...string) []string {
	argv := slices.Clone(s.Env.Argv)
	if len(argv) == 0 {
		argv = []string{"telescopectl"}
	}
	argv[0] = "telescopectl"
	return append(argv, extra...)
}

func (s *State) Confirm(question string) error {
	if s.flags.yes {
		return nil
	}
	if s.Agent.Agent || !s.Env.InTTY {
		return errs.New(errs.CodeConfirmationRequired, question+" This needs a confirmation.", errs.ExitConfirmation).
			WithNext(s.Command("--yes"))
	}
	fmt.Fprintf(s.Env.Err, "%s [y/N] ", output.Sanitize(question, false))
	var answer string
	if _, err := fmt.Fscanln(s.Env.In, &answer); err != nil {
		answer = ""
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "y", "yes":
		return nil
	}
	return errs.New(errs.CodeCanceled, "Not confirmed; nothing was done.", errs.ExitError)
}
