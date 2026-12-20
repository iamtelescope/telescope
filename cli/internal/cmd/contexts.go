package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/lock"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/session"
)

type whoAmI struct {
	Context     string   `json:"context,omitempty"`
	Kind        string   `json:"kind"`
	Name        string   `json:"name"`
	Permissions []string `json:"permissions"`
}

func newWhoAmI(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "whoami",
		Short: "Show who the server takes you for, and your global permissions",
		Args:  cobra.NoArgs,
	}
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		ctx, cancel := context.WithTimeout(cmd.Context(), callTimeout)
		defer cancel()
		cl, ctxInfo, err := s.Dial(ctx)
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		who, err := cl.Identity.WhoAmI(ctx, &telescopev1.WhoAmiRequest{})
		if err != nil {
			return output.Result{}, err
		}
		kind := strings.ToLower(strings.TrimPrefix(who.GetKind().String(), "SUBJECT_KIND_"))
		perms := who.GetPermissions()
		if perms == nil {
			perms = []string{}
		}
		return output.Result{
			Data: whoAmI{Context: ctxInfo.Name, Kind: kind, Name: who.GetName(), Permissions: perms},
			View: &output.View{Columns: []output.Column{
				{Header: "Name", Path: "name"},
				{Header: "Kind", Path: "kind"},
				{Header: "Context", Path: "context"},
				{Header: "Permissions", Path: "permissions", Wide: true},
			}, Name: "name"},
		}, nil
	})
	return RPC(Output(c, whoAmI{}), "telescope.v1.IdentityService/WhoAmi")
}

type contextRow struct {
	Name     string `json:"name"`
	Current  bool   `json:"current"`
	Server   string `json:"server,omitempty"`
	GRPC     string `json:"grpc"`
	User     string `json:"user,omitempty"`
	Storage  string `json:"storage"`
	SignedIn bool   `json:"signed_in"`
}

var contextView = &output.View{
	Columns: []output.Column{
		{Header: "Current", Path: "current"},
		{Header: "Name", Path: "name"},
		{Header: "User", Path: "user"},
		{Header: "Server", Path: "server"},
		{Header: "gRPC", Path: "grpc"},
		{Header: "Signed in", Path: "signed_in", Wide: true},
		{Header: "Storage", Path: "storage", Wide: true},
	},
	Name: "name",
}

func (s *State) contextRow(f config.File, c config.Context, check bool) contextRow {
	row := contextRow{Name: c.Name, Current: f.CurrentContext == c.Name, Server: c.Server, GRPC: c.GRPC, User: c.User, Storage: storageOf(c)}
	if check {
		if dir, err := s.ConfigDir(); err == nil {
			_, err := creds.Open(dir, c).Get(c.Name)
			row.SignedIn = err == nil
		}
	}
	return row
}

func newContext(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "context",
		Short: "List, choose, rename and delete contexts (one per Telescope server and sign-in)",
	}
	list := &cobra.Command{Use: "list", Short: "List the contexts", Args: cobra.NoArgs}
	list.RunE = s.Run(func(*cobra.Command, []string) (output.Result, error) {
		f, _, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		rows := make([]any, 0, len(f.Contexts))
		for _, c := range f.Contexts {
			rows = append(rows, s.contextRow(f, c, true))
		}
		return output.Result{Data: output.List{Items: rows}, View: contextView}, nil
	})
	get := &cobra.Command{Use: "get [name]", Short: "Show a context (default: the current one)", Args: cobra.MaximumNArgs(1)}
	get.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		f, c, err := s.namedContext(args)
		if err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: s.contextRow(f, c, true), View: contextView}, nil
	})
	use := &cobra.Command{Use: "use <name>", Short: "Make a context the current one", Args: cobra.ExactArgs(1)}
	use.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		f, path, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		i := f.Find(args[0])
		if i < 0 {
			return output.Result{}, missingContext(args[0])
		}
		f.CurrentContext = args[0]
		if err := s.SaveConfig(path, f); err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: s.contextRow(f, f.Contexts[i], false), View: contextView}, nil
	})
	rename := &cobra.Command{Use: "rename <old> <new>", Short: "Rename a context; its sign-in moves with it", Args: cobra.ExactArgs(2)}
	rename.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		return s.renameContext(cmd.Context(), args[0], args[1])
	})
	del := &cobra.Command{Use: "delete <name>", Short: "End the sign-in of a context and remove the context", Args: cobra.ExactArgs(1)}
	del.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		f, path, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		i := f.Find(args[0])
		if i < 0 {
			return output.Result{}, missingContext(args[0])
		}
		if err := s.Confirm(fmt.Sprintf("Delete context %q and end its sign-in?", args[0])); err != nil {
			return output.Result{}, err
		}
		out, err := s.logout(cmd.Context(), f.Contexts[i])
		if err != nil && !out.Removed {
			return output.Result{}, err
		}
		f.Contexts = slices.Delete(f.Contexts, i, i+1)
		if f.CurrentContext == args[0] {
			f.CurrentContext = ""
		}
		if serr := s.SaveConfig(path, f); serr != nil {
			return output.Result{}, serr
		}
		return output.Result{Data: out}, err
	})
	c.AddCommand(list, get, use, rename, del)
	return c
}

func missingContext(name string) error {
	return errs.New(errs.CodeConfig, fmt.Sprintf("Context %q does not exist.", name), errs.ExitError).
		WithNext([]string{"telescopectl", "context", "list"})
}

func (s *State) namedContext(args []string) (config.File, config.Context, error) {
	f, _, err := s.LoadConfig()
	if err != nil {
		return f, config.Context{}, err
	}
	if len(args) == 0 {
		c, err := s.CurrentContext()
		return f, c, err
	}
	i := f.Find(args[0])
	if i < 0 {
		return f, config.Context{}, missingContext(args[0])
	}
	return f, f.Contexts[i], nil
}

func (s *State) renameContext(ctx context.Context, from, to string) (output.Result, error) {
	if err := config.ValidName(to); err != nil {
		return output.Result{}, errs.Usage(err.Error())
	}
	f, path, err := s.LoadConfig()
	if err != nil {
		return output.Result{}, err
	}
	i := f.Find(from)
	if i < 0 {
		return output.Result{}, missingContext(from)
	}
	if f.Find(to) >= 0 {
		return output.Result{}, errs.Usage(fmt.Sprintf("Context %q already exists.", to))
	}
	dir, err := s.ConfigDir()
	if err != nil {
		return output.Result{}, err
	}
	l, err := lock.Acquire(ctx, session.LockPath(dir, from), 30*time.Second)
	if err != nil {
		return output.Result{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
	}
	defer l.Release()
	store := creds.Open(dir, f.Contexts[i])
	stored, err := store.Get(from)
	switch {
	case errors.Is(err, creds.ErrNotFound):
	case err != nil:
		return output.Result{}, s.credentialError(f.Contexts[i], err)
	default:
		if err := store.Set(to, stored); err != nil {
			return output.Result{}, s.credentialError(f.Contexts[i], err)
		}
	}
	f.Contexts[i].Name = to
	if f.CurrentContext == from {
		f.CurrentContext = to
	}
	if err := s.SaveConfig(path, f); err != nil {
		_ = store.Delete(to)
		return output.Result{}, err
	}
	_ = store.Delete(from)
	return output.Result{Data: s.contextRow(f, f.Contexts[i], true), View: contextView}, nil
}

var settings = map[string]string{
	"current-context": "The context a command uses when --context, TELESCOPE_CONTEXT and --server are not given"}

type setting struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

func settingNames() string {
	keys := make([]string, 0, len(settings))
	for k := range settings {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func newConfig(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "config",
		Short: "Read and change the settings of telescopectl",
		Long:  "The settings live in the config file with the contexts and the aliases; it holds no secrets. Settings: " + settingNames() + ".",
	}
	path := &cobra.Command{Use: "path", Short: "Show the path of the config file", Args: cobra.NoArgs}
	path.RunE = s.Run(func(*cobra.Command, []string) (output.Result, error) {
		p, err := s.ConfigPath()
		if err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: map[string]string{"path": p}, View: &output.View{Columns: []output.Column{{Header: "Path", Path: "path"}}, Name: "path"}}, nil
	})
	view := &cobra.Command{Use: "view", Short: "Show the whole config file", Args: cobra.NoArgs}
	view.RunE = s.Run(func(*cobra.Command, []string) (output.Result, error) {
		f, _, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: f}, nil
	})
	get := &cobra.Command{Use: "get <key>", Short: "Show a setting", Args: cobra.ExactArgs(1)}
	get.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		if _, ok := settings[args[0]]; !ok {
			return output.Result{}, errs.Usage(fmt.Sprintf("%q is not a setting; the settings are %s.", args[0], settingNames()))
		}
		f, _, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: setting{Key: args[0], Value: f.CurrentContext}, View: settingView}, nil
	})
	set := &cobra.Command{Use: "set <key> <value>", Short: "Change a setting; an empty value removes it", Args: cobra.ExactArgs(2)}
	set.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		key, value := args[0], args[1]
		f, p, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		switch key {
		case "current-context":
			if value != "" && f.Find(value) < 0 {
				return output.Result{}, missingContext(value)
			}
			f.CurrentContext = value
		default:
			return output.Result{}, errs.Usage(fmt.Sprintf("%q is not a setting; the settings are %s.", key, settingNames()))
		}
		if err := s.SaveConfig(p, f); err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: setting{Key: key, Value: value}, View: settingView}, nil
	})
	c.AddCommand(path, view, get, set)
	return c
}

var settingView = &output.View{Columns: []output.Column{{Header: "Key", Path: "key"}, {Header: "Value", Path: "value"}}, Name: "value"}

type alias struct {
	Name    string   `json:"name"`
	Command []string `json:"command"`
}

func newAlias(s *State, root *cobra.Command) *cobra.Command {
	c := &cobra.Command{
		Use:   "alias",
		Short: "Name a command you run often",
		Long:  "An alias stands for the start of a command: telescopectl <alias> [more arguments] runs the stored command with the arguments added. An alias cannot take the name of a command of telescopectl.",
	}
	set := &cobra.Command{
		Use:     "set <name> -- <command...>",
		Short:   "Store an alias",
		Example: "  telescopectl alias set prod-errors -- logs query --context prod --query 'level=error'",
		Args:    cobra.MinimumNArgs(2),
	}
	set.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		name, command := args[0], args[1:]
		if err := config.ValidName(name); err != nil {
			return output.Result{}, errs.Usage(err.Error())
		}
		if builtin(root, name) {
			return output.Result{}, errs.Usage(fmt.Sprintf("%q is a command of telescopectl; an alias cannot hide it.", name))
		}
		if !builtin(root, command[0]) {
			return output.Result{}, errs.Usage(fmt.Sprintf("%q is not a command of telescopectl.", command[0]))
		}
		if command[0] == "api" && inlineBody(command) {
			return output.Result{}, errs.Usage("An alias does not store a request body given in the command line: it could hold a secret. Put the body in a file and give -d @FILE.")
		}
		f, p, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		if f.Aliases == nil {
			f.Aliases = map[string][]string{}
		}
		f.Aliases[name] = command
		if err := s.SaveConfig(p, f); err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: alias{Name: name, Command: command}, View: aliasView}, nil
	})
	list := &cobra.Command{Use: "list", Short: "List the aliases", Args: cobra.NoArgs}
	list.RunE = s.Run(func(*cobra.Command, []string) (output.Result, error) {
		f, _, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		names := make([]string, 0, len(f.Aliases))
		for n := range f.Aliases {
			names = append(names, n)
		}
		sort.Strings(names)
		rows := make([]any, 0, len(names))
		for _, n := range names {
			rows = append(rows, alias{Name: n, Command: f.Aliases[n]})
		}
		return output.Result{Data: output.List{Items: rows}, View: aliasView}, nil
	})
	del := &cobra.Command{Use: "delete <name>", Short: "Remove an alias", Args: cobra.ExactArgs(1)}
	del.RunE = s.Run(func(_ *cobra.Command, args []string) (output.Result, error) {
		f, p, err := s.LoadConfig()
		if err != nil {
			return output.Result{}, err
		}
		command, ok := f.Aliases[args[0]]
		if !ok {
			return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Alias %q does not exist.", args[0]), errs.ExitError).
				WithNext([]string{"telescopectl", "alias", "list"})
		}
		delete(f.Aliases, args[0])
		if err := s.SaveConfig(p, f); err != nil {
			return output.Result{}, err
		}
		return output.Result{Data: alias{Name: args[0], Command: command}, View: aliasView}, nil
	})
	c.AddCommand(set, list, del)
	return c
}

var aliasView = &output.View{Columns: []output.Column{{Header: "Name", Path: "name"}, {Header: "Command", Path: "command"}}, Name: "name"}

func builtin(root *cobra.Command, name string) bool {
	for _, c := range root.Commands() {
		if c.Name() == name || c.HasAlias(name) {
			return true
		}
	}
	return name == "help"
}

func expandAlias(root *cobra.Command, f config.File, args []string) []string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") || builtin(root, args[0]) {
		return args
	}
	command, ok := f.Aliases[args[0]]
	if !ok {
		return args
	}
	return append(slices.Clone(command), args[1:]...)
}

func inlineBody(command []string) bool {
	for i, a := range command {
		var v string
		switch {
		case a == "-d" || a == "--data":
			if i+1 >= len(command) {
				return false
			}
			v = command[i+1]
		case strings.HasPrefix(a, "--data="):
			v = strings.TrimPrefix(a, "--data=")
		case strings.HasPrefix(a, "-d") && len(a) > 2:
			v = strings.TrimPrefix(strings.TrimPrefix(a, "-d"), "=")
		default:
			continue
		}
		if v != "-" && !strings.HasPrefix(v, "@") {
			return true
		}
	}
	return false
}
