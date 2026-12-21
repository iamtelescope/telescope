package cmd

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

func NewRoot(env *Env) (*cobra.Command, *State) {
	s := &State{Env: env}
	root := &cobra.Command{
		Use:   "telescopectl",
		Short: "Work with Telescope from the command line",
		Long: "telescopectl works with a Telescope server over its gRPC API: logs, connections, sources, access and settings.\n\n" +
			"Output is a table for a person and JSON for an agent; -o json always has the envelope {\"data\"|\"error\", \"next\"}.\n" +
			"Exit codes: 0 success, 1 error, 2 usage error, 3 differences (diff), 4 sign-in needed, 5 confirmation needed.",
		SilenceUsage:      true,
		SilenceErrors:     true,
		DisableAutoGenTag: true,
		PersistentPreRunE: func(c *cobra.Command, _ []string) error {
			return s.prepare(c)
		},
	}
	root.SetIn(env.In)
	root.SetOut(env.Out)
	root.SetErr(env.Err)
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return errs.Usage(err.Error())
	})
	pf := root.PersistentFlags()
	pf.StringVarP(&s.flags.output, "output", "o", "", "Output format: "+strings.Join(output.Formats, ", ")+" (default table, or json for an agent)")
	pf.StringVar(&s.flags.jq, "jq", "", "Filter the JSON envelope with a jq expression")
	pf.StringVar(&s.flags.fields, "fields", "", "Keep only these fields of each object, separated by commas (dots for nested fields)")
	pf.BoolVar(&s.flags.agent, "agent", false, "Format the output for an AI agent (JSON, no prompts)")
	pf.BoolVar(&s.flags.noAgent, "no-agent", false, "Format the output for a person even when an agent is detected")
	pf.BoolVar(&s.flags.yes, "yes", false, "Confirm a destructive action without a question")
	pf.StringVar(&s.flags.context, "context", "", "Use this context for one command (default: TELESCOPE_CONTEXT, then current-context)")
	pf.StringVar(&s.flags.server, "server", "", "Use the context signed in to this Telescope address (default: TELESCOPE_SERVER)")

	root.AddCommand(newVersion(s), newSchema(s, root), newLogin(s), newLogout(s), newAuth(s), newWhoAmI(s),
		newContext(s), newConfig(s), newAlias(s, root),
		newConnection(s), newSource(s), newView(s), newRole(s), newBinding(s), newGroup(s), newUser(s), newToken(s),
		newServiceAccount(s), newGrant(s), newGuardrails(s), newSettings(s), newQuota(s), newAudit(s), newLogs(s), newApply(s), newDiff(s), newEdit(s), newSkills(s), newMCP(s), newAPI(s))
	root.InitDefaultCompletionCmd()
	return root, s
}

func Main(env *Env, args []string) int {
	root, s := NewRoot(env)
	if path, err := config.Path(env.Getenv); err == nil {
		if f, err := config.Load(path); err == nil {
			args = expandAlias(root, f, args)
		}
	}
	root.SetArgs(args)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	err := root.ExecuteContext(ctx)
	if err == nil {
		return errs.ExitOK
	}
	e := classify(err, s.started)
	if e.Silent {
		return e.Exit
	}
	if perr := s.Printer().Error(&e.Body, e.Next); perr != nil {
		return errs.ExitError
	}
	return e.Exit
}

func classify(err error, started bool) *errs.Error {
	var e *errs.Error
	if errors.As(err, &e) {
		return e
	}
	if !started {
		return errs.Usage(err.Error())
	}
	return errs.From(err)
}
