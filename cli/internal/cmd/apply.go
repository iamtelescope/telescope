package cmd

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"gopkg.in/yaml.v3"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/manifest"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/rpc"
)

type applyResult struct {
	Kind    string   `json:"kind"`
	Address string   `json:"address"`
	Status  string   `json:"status"`
	Note    string   `json:"note,omitempty"`
	Error   any      `json:"error,omitempty"`
	Diff    []string `json:"diff,omitempty"`
	Reset   []string `json:"reset,omitempty"`
	Secrets []string `json:"secrets,omitempty"`
}

type applyOut struct {
	DryRun bool          `json:"dry_run,omitempty"`
	Items  []applyResult `json:"items"`
}

var resultView = &output.View{Name: "address", Columns: []output.Column{
	{Header: "Kind", Path: "kind"}, {Header: "Address", Path: "address"}, {Header: "Status", Path: "status"}, {Header: "Note", Path: "note"},
}}

type declFlags struct {
	files  []string
	allowE []string
	allowF []string
}

func (d *declFlags) add(c *cobra.Command) {
	c.Flags().StringArrayVarP(&d.files, "filename", "f", nil, "A manifest file, a directory of them, or - for stdin; repeat the flag for more")
	c.Flags().StringSliceVar(&d.allowE, "allow-env", nil, "Also allow secret references to these environment variables (glob patterns), besides allow-env of the context")
	c.Flags().StringSliceVar(&d.allowF, "allow-file", nil, "Also allow secret references to files in these directories, besides allow-file of the context")
}

func (d *declFlags) refs(s *State, c config.Context, read bool) (manifest.Refs, error) {
	return contextRefs(s, c, d.allowE, d.allowF, read)
}

func contextRefs(s *State, c config.Context, allowE, allowF []string, read bool) (manifest.Refs, error) {
	for _, dir := range c.AllowFile {
		if !filepath.IsAbs(dir) {
			return manifest.Refs{}, errs.New(errs.CodeConfig, fmt.Sprintf("Context %q: allow-file %q must be an absolute path.", c.Name, dir), errs.ExitError)
		}
	}
	return manifest.Refs{
		Getenv:    s.Env.Getenv,
		AllowEnv:  append(slices.Clone(c.AllowEnv), allowE...),
		AllowDirs: append(slices.Clone(c.AllowFile), allowF...),
		Read:      read,
	}, nil
}

func (s *State) printChange(w io.Writer, t *target, c change) {
	switch {
	case c.Create:
		fmt.Fprintf(w, "+ %s (new)\n", output.Sanitize(t.label(), false))
	case c.empty() && len(c.Secrets) == 0:
		return
	default:
		fmt.Fprintf(w, "~ %s\n", output.Sanitize(t.label(), false))
	}
	for _, l := range c.Lines {
		fmt.Fprintf(w, "    %s\n", output.Sanitize(l, false))
	}
	if len(c.Reset) > 0 {
		fmt.Fprintf(w, "    Not in the file, so back to the default: %s\n", output.Sanitize(strings.Join(c.Reset, ", "), false))
	}
	for _, sec := range c.Secrets {
		fmt.Fprintf(w, "    Secret %s (compared at apply)\n", output.Sanitize(sec, false))
	}
}

func newDiff(s *State) *cobra.Command {
	var d declFlags
	c := &cobra.Command{
		Use:   "diff -f FILE",
		Short: "Show what apply would change; exit 3 when something differs",
		Long:  "Reads no secret: a secret reference is shown with its name and destination and is compared by the server at apply. A field missing from the file goes back to its default. When you may edit the object, the server works out the result in a dry run, so its defaults and its order of columns are no difference; otherwise the file is compared as it is written. When the dry run fails, a warning says why.",
		Args:  cobra.NoArgs,
	}
	d.add(c)
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		cl, ctxc, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		refs, err := d.refs(s, ctxc, false)
		if err != nil {
			return output.Result{}, err
		}
		targets, err := s.loadTargets(d.files, refs)
		if err != nil {
			return output.Result{}, err
		}
		out := applyOut{Items: []applyResult{}}
		differs := false
		created := map[string]bool{}
		for _, t := range targets {
			if err := s.fetch(cmd.Context(), cl, t); err != nil {
				return output.Result{}, err
			}
			ch, err := s.compareOnServer(cmd.Context(), cl, t, created)
			if err != nil {
				return output.Result{}, err
			}
			status := "unchanged"
			switch {
			case ch.Create:
				status = "create"
				created[t.spec.Kind+" "+t.address] = true
			case !ch.empty():
				status = "update"
			case len(ch.Secrets) > 0:
				status = "secret-only"
			}
			if status == "create" || status == "update" {
				differs = true
			}
			out.Items = append(out.Items, applyResult{Kind: t.spec.Kind, Address: t.address, Status: status, Note: ch.Note, Diff: ch.Lines, Reset: ch.Reset, Secrets: ch.Secrets})
			if s.humanLines(cmd) {
				s.printChange(s.Env.Out, t, ch)
				if ch.Note != "" {
					fmt.Fprintf(s.Env.Err, "Warning: %s: %s\n", output.Sanitize(t.label(), false), output.Sanitize(ch.Note, false))
				}
			}
		}
		if s.humanLines(cmd) {
			if !differs {
				fmt.Fprintln(s.Env.Err, "No differences.")
			}
		} else if err := s.Printer().Result(output.Result{Data: out, View: resultView}); err != nil {
			return output.Result{}, err
		}
		if differs {
			return output.Result{}, errs.Status(errs.ExitDifferent)
		}
		return output.Result{Printed: true}, nil
	})
	return Output(c, applyOut{})
}

func newApply(s *State) *cobra.Command {
	var d declFlags
	var dryRun, force, ignoreManager bool
	c := &cobra.Command{
		Use:   "apply -f FILE",
		Short: "Make objects match manifests: create the missing ones, update the others",
		Long: "The file is the truth about each object it names: a field missing from it goes back to its default, a secret missing from it stays. " +
			"Objects are written one at a time, in the order of their dependencies, and nothing is deleted. Changing an existing object needs a confirmation. " +
			"Each update carries the etag read just before it, so a change made meanwhile fails instead of being overwritten.",
		Args: cobra.NoArgs,
	}
	d.add(c)
	c.Flags().BoolVar(&dryRun, "dry-run", false, "Run every check on the server and change nothing; read no secret")
	c.Flags().BoolVar(&force, "force", false, "Write even when an object changed after it was read")
	c.Flags().BoolVar(&ignoreManager, ignoreManagerFlag, false, ignoreManagerUsage)
	c.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		cl, ctxc, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		refs, err := d.refs(s, ctxc, !dryRun)
		if err != nil {
			return output.Result{}, err
		}
		targets, err := s.loadTargets(d.files, refs)
		if err != nil {
			return output.Result{}, err
		}
		changes := make([]change, len(targets))
		created := map[string]bool{}
		risky := false
		var preview bytes.Buffer
		for i, t := range targets {
			if err := s.fetch(cmd.Context(), cl, t); err != nil {
				return output.Result{}, err
			}
			ch, err := t.compare()
			if err != nil {
				return output.Result{}, err
			}
			changes[i] = ch
			if ch.Create {
				created[t.spec.Kind+" "+t.address] = true
				continue
			}
			if !ch.empty() || len(ch.Secrets) > 0 {
				risky = true
				s.printChange(&preview, t, ch)
			}
		}
		if risky && !dryRun {
			if s.Env.InTTY && !s.Agent.Agent && !s.flags.yes {
				_, _ = io.Copy(s.Env.Err, &preview)
			}
			if err := s.Confirm("Apply these changes to existing objects?"); err != nil {
				return output.Result{}, err
			}
		}
		out := applyOut{DryRun: dryRun, Items: []applyResult{}}
		failed := false
		var next [][]string
		hint := ""
		for i, t := range targets {
			r := applyResult{Kind: t.spec.Kind, Address: t.address, Secrets: changes[i].Secrets}
			switch {
			case failed:
				r.Status = "skipped"
			case changes[i].empty() && len(changes[i].Secrets) == 0:
				r.Status = "unchanged"
			default:
				res, err := s.write(cmd.Context(), cl, t, applyOpts{dryRun: dryRun, force: force, ignoreManager: ignoreManager, created: created})
				if err != nil {
					e := errs.From(err)
					r.Status, r.Note, r.Error = "failed", failureNote(e), e.Body
					failed, next, hint = true, e.Next, e.Body.Hint
				} else {
					r.Status, r.Note = res.status, res.note
				}
			}
			out.Items = append(out.Items, r)
		}
		if failed {
			if err := s.Printer().Result(output.Result{Data: out, View: resultView, Next: next}); err != nil {
				return output.Result{}, err
			}
			for _, r := range out.Items {
				if r.Status == "failed" {
					fmt.Fprintf(s.Env.Err, "Error: %s %s: %s\n", r.Kind, output.Sanitize(r.Address, false), output.Sanitize(r.Note, false))
					if hint != "" {
						fmt.Fprintf(s.Env.Err, "Hint: %s\n", output.Sanitize(hint, false))
					}
				}
			}
			fmt.Fprintln(s.Env.Err, "apply stopped at the first failure: the objects before it are written, the ones after it are not. Fix it and run apply again; unchanged objects are not written twice.")
			return output.Result{}, errs.Status(errs.ExitError)
		}
		return output.Result{Data: out, View: resultView}, nil
	})
	return Output(c, applyOut{})
}

func failureNote(e *errs.Error) string {
	keys := make([]string, 0, len(e.Body.Fields))
	for k := range e.Body.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	note := e.Body.Message
	for _, k := range keys {
		note += "; " + k + ": " + e.Body.Fields[k]
	}
	return note
}

func parseEditAddress(raw string) (kindSpec, []string, error) {
	parts := strings.Split(strings.Trim(raw, "/"), "/")
	name, rest := parts[0], parts[1:]
	var spec kindSpec
	found := false
	for _, k := range kindSpecs {
		for _, n := range k.Names {
			if n == name {
				spec, found = k, true
			}
		}
	}
	switch {
	case name == "guardrails" && len(rest) == 1 && rest[0] == "system":
		spec, rest, found = mustSpec("SystemGuardrails"), nil, true
	case name == "override" && len(rest) > 0 && rest[0] == "system":
		spec, rest, found = mustSpec("SystemGuardrailOverride"), rest[1:], true
	}
	if !found || spec.Object == "" {
		return spec, nil, errs.Usage(fmt.Sprintf("%q: edit takes KIND/ADDRESS, such as connection/prod, view/SOURCE/SLUG, role/KIND/SLUG, guardrails/source/SLUG, guardrails/system, override/source/SLUG/user/NAME or settings.", raw))
	}
	return spec, rest, nil
}

func mustSpec(kind string) kindSpec {
	k, _ := specOf(kind)
	return k
}

func editRequest(spec kindSpec, parts []string, raw string) (proto.Message, error) {
	md := mustMethod(spec.Get).Input()
	req := rpc.New(md).ProtoReflect()
	for _, key := range spec.Meta {
		fd := md.Fields().ByName(protoreflect.Name(key))
		take := 1
		if fd.Kind() == protoreflect.MessageKind {
			take = 2
			if len(parts) > 0 && parts[0] == "global" {
				take = 1
			}
		}
		if len(parts) < take {
			return nil, errs.Usage(fmt.Sprintf("%q: the address of a %s is %s.", raw, spec.Kind, strings.Join(spec.Meta, "/")))
		}
		if err := setValue(req, fd, []string{strings.Join(parts[:take], "/")}); err != nil {
			return nil, errs.Usage(fmt.Sprintf("%q: %v", raw, err))
		}
		parts = parts[take:]
	}
	if len(parts) > 0 {
		return nil, errs.Usage(fmt.Sprintf("%q: too many parts for a %s address (%s).", raw, spec.Kind, strings.Join(spec.Meta, "/")))
	}
	return req.Interface(), nil
}

func (s *State) editor() (string, error) {
	for _, k := range []string{"TELESCOPE_EDITOR", "VISUAL", "EDITOR"} {
		if v := strings.TrimSpace(s.Env.Getenv(k)); v != "" {
			return v, nil
		}
	}
	if !s.Env.InTTY {
		return "", errs.Usage("edit needs an editor: set EDITOR, or use get -o yaml and apply.")
	}
	return "vi", nil
}

func newEdit(s *State) *cobra.Command {
	var force, ignoreManager bool
	var allowE, allowF []string
	c := &cobra.Command{
		Use:   "edit KIND/ADDRESS",
		Short: "Change an object in your editor; the write fails if someone changed it meanwhile",
		Long:  "Addresses: connection/prod, source/app, serviceaccount/bot, group/ops, view/SOURCE/SLUG, role/KIND/SLUG, guardrails/source/SLUG, guardrails/system, override/source/SLUG/user/NAME, override/system/user/NAME, settings.",
		Args:  cobra.ExactArgs(1),
	}
	c.Flags().BoolVar(&force, "force", false, "Write even when the object changed while you edited it")
	c.Flags().BoolVar(&ignoreManager, ignoreManagerFlag, false, ignoreManagerUsage)
	c.Flags().StringSliceVar(&allowE, "allow-env", nil, "Also allow secret references to these environment variables (glob patterns), besides allow-env of the context")
	c.Flags().StringSliceVar(&allowF, "allow-file", nil, "Also allow secret references to files in these directories, besides allow-file of the context")
	c.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		if s.Agent.Agent {
			return output.Result{}, errs.Usage("edit opens an editor for a person; an agent uses get -o yaml, then apply -f.").
				WithNext([]string{"telescopectl", "apply", "--help"})
		}
		spec, parts, err := parseEditAddress(args[0])
		if err != nil {
			return output.Result{}, err
		}
		req, err := editRequest(spec, parts, args[0])
		if err != nil {
			return output.Result{}, err
		}
		editor, err := s.editor()
		if err != nil {
			return output.Result{}, err
		}
		cl, ctxc, err := s.Dial(cmd.Context())
		if err != nil {
			return output.Result{}, err
		}
		defer cl.Close()
		refs, err := contextRefs(s, ctxc, allowE, allowF, true)
		if err != nil {
			return output.Result{}, err
		}
		current, err := rpc.Call(cmd.Context(), cl, mustMethod(spec.Get), req)
		if err != nil {
			return output.Result{}, err
		}
		address := map[string]string{}
		rm := req.ProtoReflect()
		for _, key := range spec.Meta {
			if current.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(key)) == nil {
				address[key] = addressText(rm, rm.Descriptor().Fields().ByName(protoreflect.Name(key)))
			}
		}
		doc, err := manifest.Encode(spec.Kind, current, spec.Meta, address)
		if err != nil {
			return output.Result{}, err
		}
		before, err := yaml.Marshal(doc)
		if err != nil {
			return output.Result{}, err
		}
		dir, err := os.MkdirTemp("", "telescopectl-edit-")
		if err != nil {
			return output.Result{}, err
		}
		file := filepath.Join(dir, strings.ToLower(spec.Kind)+".yaml")
		if err := os.WriteFile(file, before, 0o600); err != nil {
			return output.Result{}, err
		}
		keep := true
		defer func() {
			if !keep {
				_ = os.RemoveAll(dir)
			}
		}()
		run := exec.CommandContext(cmd.Context(), "sh", "-c", editor+` "$1"`, "sh", file)
		run.Stdin, run.Stdout, run.Stderr = os.Stdin, os.Stderr, os.Stderr
		if err := run.Run(); err != nil {
			keep = false
			return output.Result{}, errs.New(errs.CodeCanceled, fmt.Sprintf("The editor failed (%v); nothing was written.", err), errs.ExitError)
		}
		after, err := os.ReadFile(file)
		if err != nil {
			return output.Result{}, err
		}
		if bytes.Equal(before, after) {
			keep = false
			fmt.Fprintln(s.Env.Err, "Nothing changed; nothing was written.")
			return output.Result{Printed: true}, nil
		}
		docs, err := manifest.Parse(after, file, dir)
		if err != nil {
			return output.Result{}, errs.Usage(fmt.Sprintf("%v. Your version is kept in %s.", err, file))
		}
		if len(docs) != 1 || docs[0].Kind != spec.Kind {
			return output.Result{}, errs.Usage(fmt.Sprintf("The file must stay one %s. Your version is kept in %s.", spec.Kind, file))
		}
		t, err := newTarget(docs[0], refs)
		if err != nil {
			return output.Result{}, errs.Usage(fmt.Sprintf("%v Your version is kept in %s.", err, file))
		}
		if !proto.Equal(t.getReq, req) {
			return output.Result{}, errs.Usage(fmt.Sprintf("The address of the object changed; edit cannot move or rename it. Your version is kept in %s.", file))
		}
		t.current = current
		res, err := s.write(cmd.Context(), cl, t, applyOpts{force: force, ignoreManager: ignoreManager})
		if err != nil {
			e := errs.From(err)
			if e.Body.Code == "aborted" {
				e.Body.Message = fmt.Sprintf("%s changed while you edited it; nothing was written. Your version is kept in %s; run edit again.", t.label(), file)
			} else {
				e.Body.Message += fmt.Sprintf(" Your version is kept in %s.", file)
			}
			return output.Result{}, e
		}
		keep = false
		return output.Result{Data: applyResult{Kind: spec.Kind, Address: t.address, Status: res.status, Note: res.note}, View: resultView}, nil
	})
	return Output(c, applyResult{})
}
