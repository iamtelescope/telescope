package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(t *testing.T, env map[string]string, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Main(&Env{
		In:     strings.NewReader(""),
		Out:    &out,
		Err:    &errOut,
		Getenv: func(k string) string { return env[k] },
		Argv:   append([]string{"telescopectl"}, args...),
	}, args)
	return out.String(), errOut.String(), code
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if os.Getenv("TELESCOPE_UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%s: %v (run with TELESCOPE_UPDATE_GOLDEN=1 to write it)", path, err)
	}
	if string(want) != got {
		t.Errorf("%s changed; review the difference and run with TELESCOPE_UPDATE_GOLDEN=1.\n--- want\n%s\n--- got\n%s", path, want, got)
	}
}

func goldenName(path string) string {
	return strings.ReplaceAll(path, " ", "_")
}

func TestHelpAndSchemaGolden(t *testing.T) {
	root := testRoot(t)
	paths := []string{}
	for _, c := range allCommands(root) {
		paths = append(paths, c.CommandPath())
	}
	for _, p := range paths {
		args := strings.Fields(strings.TrimPrefix(p, "telescopectl"))
		name := goldenName(p)
		out, errOut, code := runCLI(t, nil, append(args, "--help")...)
		if code != 0 {
			t.Fatalf("%s --help: exit %d: %s", p, code, errOut)
		}
		golden(t, filepath.Join("help", name+".txt"), out)
		if len(args) == 0 {
			continue
		}
		out, errOut, code = runCLI(t, nil, append([]string{"schema", "-o", "json"}, args...)...)
		if code != 0 {
			t.Fatalf("schema %s: exit %d: %s", p, code, errOut)
		}
		golden(t, filepath.Join("schema", name+".json"), out)
	}
	out, errOut, code := runCLI(t, nil, "schema", "-o", "json")
	if code != 0 {
		t.Fatalf("schema: exit %d: %s", code, errOut)
	}
	golden(t, filepath.Join("schema", "index.json"), out)
}
