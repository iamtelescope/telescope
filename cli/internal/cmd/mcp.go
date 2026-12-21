package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/iamtelescope/telescope/cli/internal/errs"
	"github.com/iamtelescope/telescope/cli/internal/localfs"
	"github.com/iamtelescope/telescope/cli/internal/output"
)

const mcpClientID = "telescope-mcp"

type mcpInstalled struct {
	Client  string   `json:"client"`
	Scope   string   `json:"scope"`
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	Command []string `json:"command,omitempty"`
	File    string   `json:"file,omitempty"`
	Then    string   `json:"then"`
}

var mcpView = &output.View{Name: "client", Columns: []output.Column{
	{Header: "Client", Path: "client"}, {Header: "Scope", Path: "scope"}, {Header: "URL", Path: "url"}, {Header: "Then", Path: "then"},
}}

func newMCP(s *State) *cobra.Command {
	c := &cobra.Command{
		Use:   "mcp",
		Short: "Connect an AI client to the MCP server of Telescope",
		Long:  "telescopectl has no MCP server of its own: the server of Telescope has one at /mcp. With a shell, an agent should use telescopectl instead; MCP is for clients without one.",
	}
	var claude, codex, cursor bool
	var scope, name string
	install := &cobra.Command{
		Use:   "install --claude|--codex|--cursor",
		Short: "Add the MCP server of the current context to a client; the client signs in itself, no key is written",
		Long: "Claude Code and Codex are set up by their own commands (claude mcp add, codex mcp add), run without a shell; when the program is not on PATH, the command is printed. " +
			"Cursor has no such command, so its mcp.json gets the address and keeps its other keys. Codex keeps MCP servers only in your home directory: use --scope global.",
		Args: cobra.NoArgs,
	}
	install.Flags().BoolVar(&claude, "claude", false, "Claude Code")
	install.Flags().BoolVar(&codex, "codex", false, "Codex")
	install.Flags().BoolVar(&cursor, "cursor", false, "Cursor")
	install.Flags().StringVar(&scope, "scope", "project", "Where: project (the current directory) or global (your user)")
	install.Flags().StringVar(&name, "name", "telescope", "Name of the server in the client")
	install.RunE = s.Run(func(cmd *cobra.Command, _ []string) (output.Result, error) {
		if !claude && !codex && !cursor {
			return output.Result{}, errs.Usage("Name the client: --claude, --codex or --cursor.")
		}
		if scope != "project" && scope != "global" {
			return output.Result{}, errs.Usage(fmt.Sprintf("--scope %q: use project or global.", scope))
		}
		if codex && scope != "global" {
			return output.Result{}, errs.Usage("Codex keeps MCP servers only in ~/.codex/config.toml: add --scope global.")
		}
		ctxc, err := s.CurrentContext()
		if err != nil {
			return output.Result{}, err
		}
		if ctxc.Server == "" {
			return output.Result{}, errs.New(errs.CodeConfig, fmt.Sprintf("Context %q has no web address: it was made with --grpc-addr alone, so the address of /mcp is not known.", ctxc.Name), errs.ExitError)
		}
		url := strings.TrimRight(ctxc.Server, "/") + "/mcp"
		var rows []any
		if claude {
			claudeScope := "project"
			if scope == "global" {
				claudeScope = "user"
			}
			argv := []string{"claude", "mcp", "add", "--transport", "http", "--client-id", mcpClientID, "--scope", claudeScope, name, url}
			if err := s.runClient(cmd, argv); err != nil {
				return output.Result{}, err
			}
			rows = append(rows, mcpInstalled{Client: "claude", Scope: scope, Name: name, URL: url, Command: argv, Then: "run /mcp in Claude Code and sign in"})
		}
		if codex {
			argv := []string{"codex", "mcp", "add", name, "--url", url, "--oauth-client-id", mcpClientID}
			if err := s.runClient(cmd, argv); err != nil {
				return output.Result{}, err
			}
			rows = append(rows, mcpInstalled{Client: "codex", Scope: scope, Name: name, URL: url, Command: argv, Then: "run codex mcp login " + name})
		}
		if cursor {
			file, err := s.writeCursor(scope, name, url)
			var usage *errs.Error
			switch {
			case errors.As(err, &usage):
				return output.Result{}, err
			case err != nil:
				return output.Result{}, errs.New(errs.CodeConfig, err.Error(), errs.ExitError)
			}
			rows = append(rows, mcpInstalled{Client: "cursor", Scope: scope, Name: name, URL: url, File: file, Then: "open the MCP settings of Cursor and sign in"})
		}
		return output.Result{Data: output.List{Items: rows}, View: mcpView}, nil
	})
	Output(install, output.List{Items: []any{mcpInstalled{}}})
	c.AddCommand(install)
	return c
}

func (s *State) runClient(cmd *cobra.Command, argv []string) error {
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return errs.New(errs.CodeConfig, fmt.Sprintf("%s is not on PATH. Run this yourself: %s", argv[0], output.Command(argv)), errs.ExitError)
	}
	run := exec.CommandContext(cmd.Context(), path, argv[1:]...)
	var out bytes.Buffer
	run.Stdout, run.Stderr = &out, &out
	if err := run.Run(); err != nil {
		return errs.New(errs.CodeConfig, fmt.Sprintf("%s failed (%v): %s", output.Command(argv), err, output.Sanitize(strings.TrimSpace(out.String()), false)), errs.ExitError)
	}
	return nil
}

var cursorFile = filepath.Join(".cursor", "mcp.json")

const maxCursorFile = 1 << 20

func (s *State) writeCursor(scope, name, url string) (string, error) {
	base, err := s.scopeBase(scope)
	if err != nil {
		return "", err
	}
	t, err := localfs.Open(base)
	if err != nil {
		return "", err
	}
	defer t.Close()
	file := t.Path(cursorFile)
	doc := map[string]any{}
	mode, found, err := t.Mode(cursorFile)
	if err != nil {
		return file, err
	}
	if !found {
		mode = 0o644
	}
	raw, _, err := t.Read(cursorFile, maxCursorFile)
	if err != nil {
		return file, err
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&doc); err != nil {
			return file, fmt.Errorf("%s is not valid JSON (%v); it was not changed", file, err)
		}
	}
	servers, ok := doc["mcpServers"].(map[string]any)
	if !ok {
		if _, there := doc["mcpServers"]; there {
			return file, fmt.Errorf("%s: mcpServers is not an object; it was not changed", file)
		}
		servers = map[string]any{}
	}
	servers[name] = map[string]any{"url": url}
	doc["mcpServers"] = servers
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return file, err
	}
	return file, t.Write(cursorFile, append(out, '\n'), mode)
}
