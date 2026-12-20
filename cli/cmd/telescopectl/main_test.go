package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/rogpeppe/go-internal/testscript"
	"github.com/zalando/go-keyring"

	"github.com/iamtelescope/telescope/cli/internal/fakeserver"
)

func TestMain(m *testing.M) {
	testscript.Main(m, map[string]func(){
		"telescopectl": func() {
			keyring.MockInit()
			env := environment()
			env.OpenURL = followAsABrowser
			env.Hostname = func() (string, error) { return "test-host", nil }
			if os.Getenv("FAKE_IN_TTY") != "" {
				env.InTTY = true
				env.ReadSecret = func(prompt string) (string, error) {
					fmt.Fprint(os.Stderr, prompt)
					return os.Getenv("FAKE_SECRET"), nil
				}
			}
			os.Exit(run(env))
		},
	})
}

func followAsABrowser(addr string) error {
	if os.Getenv("FAKE_NO_BROWSER") != "" {
		go func() { _ = follow(addr) }()
		return errors.New("no display")
	}
	return follow(addr)
}

func follow(addr string) error {
	resp, err := http.Get(addr)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

func TestScripts(t *testing.T) {
	testscript.Run(t, testscript.Params{
		Dir: filepath.Join("testdata", "script"),
		Cmds: map[string]func(ts *testscript.TestScript, neg bool, args []string){
			"exitcode": exitcode,
		},
		Setup: func(env *testscript.Env) error {
			callLog := filepath.Join(env.WorkDir, "calls.log")
			var opts fakeserver.Options
			if raw, err := os.ReadFile(filepath.Join(env.WorkDir, "fake.json")); err == nil {
				if err := json.Unmarshal(raw, &opts); err != nil {
					return fmt.Errorf("fake.json: %w", err)
				}
			}
			srv, err := fakeserver.Start(callLog, opts)
			if err != nil {
				return err
			}
			env.Defer(srv.Stop)
			dir := filepath.Join(env.WorkDir, ".config", "telescope")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			cfg := fmt.Sprintf("current-context: fake\ncontexts:\n  - name: fake\n    grpc: http://%s\n  - name: gone\n    grpc: http://127.0.0.1:1\n", srv.Addr)
			if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600); err != nil {
				return err
			}
			env.Setenv("XDG_CONFIG_HOME", filepath.Join(env.WorkDir, ".config"))
			env.Setenv("FAKE_TOKEN", fakeserver.Token)
			env.Setenv("FAKE_VERSION", fakeserver.Version)
			env.Setenv("FAKE_SERVER", srv.Issuer)
			env.Setenv("FAKE_GRPC", "http://"+srv.Addr)
			for _, k := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_SANDBOX", "CODEX_HOME", "GEMINI_CLI", "CURSOR_AGENT", "AI_AGENT", "AGENT", "TELESCOPE_AGENT", "TELESCOPE_TOKEN", "TELESCOPE_CONTEXT", "TELESCOPE_SERVER", "FAKE_NO_BROWSER", "FAKE_IN_TTY", "FAKE_SECRET"} {
				env.Setenv(k, "")
			}
			return nil
		},
	})
}

func exitcode(ts *testscript.TestScript, neg bool, args []string) {
	if neg || len(args) < 2 {
		ts.Fatalf("usage: exitcode N command [args...]")
	}
	want, err := strconv.Atoi(args[0])
	if err != nil {
		ts.Fatalf("exitcode: %v", err)
	}
	got := 0
	if err := ts.Exec(args[1], args[2:]...); err != nil {
		var ee *exec.ExitError
		if !errors.As(err, &ee) {
			ts.Fatalf("exitcode: %v", err)
		}
		got = ee.ExitCode()
	}
	if got != want {
		ts.Fatalf("exit code %d, want %d", got, want)
	}
}
