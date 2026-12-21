package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/localfs"
	"github.com/iamtelescope/telescope/cli/internal/output"
	"github.com/iamtelescope/telescope/cli/internal/skills"
	"github.com/iamtelescope/telescope/cli/internal/version"
)

const skillsManifest = ".telescopectl.json"

var skillRoots = []string{filepath.Join(".claude", "skills"), filepath.Join(".agents", "skills")}

type skillsRecord struct {
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

type skillFile struct {
	Root   string `json:"root"`
	Path   string `json:"path"`
	Status string `json:"status"`
}

var skillView = &output.View{Name: "path", Columns: []output.Column{
	{Header: "Root", Path: "root"}, {Header: "Path", Path: "path"}, {Header: "Status", Path: "status"},
}}

func (s *State) homeDir() (string, error) {
	if h := s.Env.Getenv("HOME"); h != "" {
		return h, nil
	}
	return os.UserHomeDir()
}

func (s *State) scopeBase(scope string) (string, error) {
	switch scope {
	case "project":
		return os.Getwd()
	case "global":
		return s.homeDir()
	}
	return "", errs.Usage(fmt.Sprintf("--scope %q: use project or global.", scope))
}

const maxSkillsRecord = 1 << 20

func readRecord(t *localfs.Tree, root string) (skillsRecord, error) {
	rec := skillsRecord{Files: map[string]string{}}
	raw, ok, err := t.Read(filepath.Join(root, skillsManifest), maxSkillsRecord)
	if err != nil || !ok {
		return rec, err
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return rec, fmt.Errorf("%s: %v", t.Path(filepath.Join(root, skillsManifest)), err)
	}
	if rec.Files == nil {
		rec.Files = map[string]string{}
	}
	return rec, nil
}

func writeRecord(t *localfs.Tree, root string, rec skillsRecord) error {
	if len(rec.Files) == 0 {
		return t.Remove(filepath.Join(root, skillsManifest))
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return t.Write(filepath.Join(root, skillsManifest), append(raw, '\n'), 0o644)
}

func diskHash(t *localfs.Tree, path string) (string, bool, error) {
	raw, ok, err := t.Read(path, 0)
	if err != nil || !ok {
		return "", false, err
	}
	return skills.Hash(raw), true, nil
}

func skillStatus(t *localfs.Tree, rec skillsRecord, key, path string, want []byte) (string, error) {
	have, ok, err := diskHash(t, path)
	if err != nil || !ok {
		return "missing", err
	}
	known, ours := rec.Files[key]
	switch {
	case have == skills.Hash(want):
		return "current", nil
	case !ours:
		return "not ours", nil
	case have != known:
		return "modified", nil
	}
	return "outdated", nil
}

func shippedSkills() map[string]bool {
	out := map[string]bool{}
	for _, f := range skills.Files() {
		out[f.Path] = true
	}
	return out
}

func newSkills(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "skills",
		Short: "Install the skills that teach an AI agent to use telescopectl",
		Long:  "The skills are built into this binary, so they always match its version. They go to .claude/skills and .agents/skills, in the current directory (--scope project) or in your home directory (--scope global). A file you changed is never overwritten without --force.",
	}
	var scope string
	var force bool
	run := func(act func(t *localfs.Tree, root string, rec *skillsRecord) ([]skillFile, error)) func(*cobra.Command, []string) (output.Result, error) {
		return func(*cobra.Command, []string) (output.Result, error) {
			base, err := s.scopeBase(scope)
			if err != nil {
				return output.Result{}, err
			}
			t, err := localfs.Open(base)
			if err != nil {
				return output.Result{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
			}
			defer t.Close()
			var rows []any
			for _, root := range skillRoots {
				rec, err := readRecord(t, root)
				if err != nil {
					return output.Result{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
				}
				got, err := act(t, root, &rec)
				if err != nil {
					return output.Result{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
				}
				for _, f := range got {
					rows = append(rows, f)
				}
			}
			return output.Result{Data: output.List{Items: rows}, View: skillView}, nil
		}
	}
	install := &cobra.Command{Use: "install", Short: "Write the skills; a file you changed is kept unless --force", Args: cobra.NoArgs}
	install.RunE = s.Run(run(func(t *localfs.Tree, root string, rec *skillsRecord) ([]skillFile, error) {
		var out []skillFile
		for _, f := range skills.Files() {
			path := filepath.Join(root, filepath.FromSlash(f.Path))
			st, err := skillStatus(t, *rec, f.Path, path, f.Content)
			if err != nil {
				return nil, err
			}
			row := skillFile{Root: root, Path: f.Path}
			switch {
			case st == "current":
				row.Status = "unchanged"
			case (st == "modified" || st == "not ours") && !force:
				row.Status = "kept: " + st + "; --force overwrites it"
			default:
				if err := t.Write(path, f.Content, 0o644); err != nil {
					return nil, err
				}
				row.Status = "written"
			}
			if !strings.HasPrefix(row.Status, "kept") {
				rec.Files[f.Path] = skills.Hash(f.Content)
			}
			out = append(out, row)
		}
		rec.Version = version.Version
		return out, writeRecord(t, root, *rec)
	}))

	status := &cobra.Command{Use: "status", Short: "Show which skills are installed, outdated or changed by you", Args: cobra.NoArgs}
	status.RunE = s.Run(run(func(t *localfs.Tree, root string, rec *skillsRecord) ([]skillFile, error) {
		var out []skillFile
		for _, f := range skills.Files() {
			st, err := skillStatus(t, *rec, f.Path, filepath.Join(root, filepath.FromSlash(f.Path)), f.Content)
			if err != nil {
				return nil, err
			}
			out = append(out, skillFile{Root: root, Path: f.Path, Status: st})
		}
		return out, nil
	}))

	uninstall := &cobra.Command{Use: "uninstall", Short: "Remove the skills telescopectl wrote; a file you changed is kept unless --force", Args: cobra.NoArgs}
	uninstall.RunE = s.Run(func(cmd *cobra.Command, args []string) (output.Result, error) {
		if err := s.Confirm("Remove the skills of telescopectl?"); err != nil {
			return output.Result{}, err
		}
		shipped := shippedSkills()
		return run(func(t *localfs.Tree, root string, rec *skillsRecord) ([]skillFile, error) {
			var out []skillFile
			paths := make([]string, 0, len(rec.Files))
			for p := range rec.Files {
				paths = append(paths, p)
			}
			sort.Strings(paths)
			for _, p := range paths {
				row := skillFile{Root: root, Path: p}
				if !shipped[p] {
					row.Status = "kept: not a file of telescopectl"
					delete(rec.Files, p)
					out = append(out, row)
					continue
				}
				path := filepath.Join(root, filepath.FromSlash(p))
				have, ok, err := diskHash(t, path)
				if err != nil {
					return nil, err
				}
				switch {
				case !ok:
					row.Status = "missing"
					delete(rec.Files, p)
				case have != rec.Files[p] && !force:
					row.Status = "kept: modified; --force removes it"
				default:
					if err := t.Remove(path); err != nil {
						return nil, err
					}
					t.RemoveEmptyDir(filepath.Dir(path))
					row.Status = "removed"
					delete(rec.Files, p)
				}
				out = append(out, row)
			}
			if err := writeRecord(t, root, *rec); err != nil {
				return nil, err
			}
			t.RemoveEmptyDir(root)
			t.RemoveEmptyDir(filepath.Dir(root))
			return out, nil
		})(cmd, args)
	})

	for _, sub := range []*cobra.Command{install, status, uninstall} {
		sub.Flags().StringVar(&scope, "scope", "project", "Where: project (the current directory) or global (your home directory)")
		if sub != status {
			sub.Flags().BoolVar(&force, "force", false, "Also overwrite or remove files you changed")
		}
		Output(sub, output.List{Items: []any{skillFile{}}})
	}
	c.AddCommand(install, status, uninstall)
	return c
}
