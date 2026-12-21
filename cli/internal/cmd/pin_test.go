package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/cli/internal/config"
	"github.com/iamtelescope/telescope/cli/internal/fakeserver"
)

func TestASignInIsSentOnlyToItsAddress(t *testing.T) {
	work := t.TempDir()
	srv, err := fakeserver.Start(filepath.Join(work, "calls.log"), fakeserver.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	env := map[string]string{"XDG_CONFIG_HOME": work}
	run := func(stdin string, args ...string) (string, int) {
		var out, errOut bytes.Buffer
		code := Main(&Env{
			In: strings.NewReader(stdin), Out: &out, Err: &errOut,
			Getenv: func(k string) string { return env[k] },
			Argv:   append([]string{"telescopectl"}, args...),
		}, args)
		return out.String() + errOut.String(), code
	}
	if out, code := run(fakeserver.Token+"\n", "login", "--grpc-addr", "http://"+srv.Addr, "--with-token", "--insecure-storage", "--context", "ci"); code != 0 {
		t.Fatalf("login: %d %s", code, out)
	}

	other, err := fakeserver.Start(filepath.Join(work, "other.log"), fakeserver.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Stop)
	path := filepath.Join(work, "telescope", "config.yaml")
	f, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Contexts[f.Find("ci")].GRPC = "http://" + other.Addr
	if err := config.Save(path, f); err != nil {
		t.Fatal(err)
	}
	out, code := run("", "whoami", "--context", "ci", "-o", "json")
	if code != 1 || !strings.Contains(out, "not sent to another address") {
		t.Fatalf("got %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(work, "other.log")); !os.IsNotExist(err) {
		t.Error("the other server was called")
	}
}
