package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
)

func TestParseGRPC(t *testing.T) {
	good := map[string]Target{
		"https://telescope.example.com":      {Addr: "telescope.example.com:443"},
		"https://telescope.example.com:9900": {Addr: "telescope.example.com:9900"},
		"http://127.0.0.1:9900":              {Addr: "127.0.0.1:9900", Insecure: true},
		"http://localhost:9900":              {Addr: "localhost:9900", Insecure: true},
		"http://[::1]:9900":                  {Addr: "[::1]:9900", Insecure: true},
	}
	for in, want := range good {
		got, err := ParseGRPC(in, false)
		if err != nil || got != want {
			t.Errorf("ParseGRPC(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{
		"", "telescope.example.com:9900", "http://telescope.example.com:9900", "http://10.0.0.1:9900",
		"grpc://127.0.0.1:9900", "https://user@host", "https://host/path", "https://host?q=1", "https://:9900",
	} {
		if _, err := ParseGRPC(bad, false); err == nil {
			t.Errorf("ParseGRPC(%q) is accepted", bad)
		}
	}
}

func TestPlaintextIsAnExplicitChoice(t *testing.T) {
	got, err := ParseGRPC("http://telescope.internal:9900", true)
	if err != nil || got != (Target{Addr: "telescope.internal:9900", Insecure: true}) {
		t.Errorf("got %+v %v", got, err)
	}
	if _, err := ParseGRPC("ftp://telescope.internal:9900", true); err == nil {
		t.Error("--plaintext does not open other schemes")
	}
}

func TestSaveRoundTripsAndKeepsTheFilePrivate(t *testing.T) {
	p := filepath.Join(t.TempDir(), "telescope", "config.yaml")
	in := File{
		CurrentContext: "prod",
		Contexts:       []Context{{Name: "prod", Server: "https://prod.example.com", GRPC: "https://prod.example.com:9900", User: "ann"}},
		Aliases:        map[string][]string{"tail-prod": {"logs", "tail", "--context", "prod"}},
	}
	if err := Save(p, in); err != nil {
		t.Fatal(err)
	}
	out, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if out.CurrentContext != "prod" || len(out.Contexts) != 1 || !reflect.DeepEqual(out.Contexts[0], in.Contexts[0]) || len(out.Aliases["tail-prod"]) != 4 {
		t.Errorf("got %+v", out)
	}
	if st, err := os.Stat(p); err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Errorf("mode %v %v", st.Mode(), err)
	}
}

func TestValidName(t *testing.T) {
	for _, good := range []string{"prod", "telescope.example.com", "a_b-c", "X1"} {
		if err := ValidName(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
	for _, bad := range []string{"", "-x", "a b", "a/b", "../x", "ä"} {
		if err := ValidName(bad); err == nil {
			t.Errorf("%q is accepted", bad)
		}
	}
}

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadAndResolve(t *testing.T) {
	p := write(t, `current-context: prod
contexts:
  - name: prod
    grpc: https://prod.example.com
  - name: local
    grpc: http://127.0.0.1:9900
`)
	f, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.Resolve("")
	if err != nil || c.Name != "prod" {
		t.Errorf("current: %+v %v", c, err)
	}
	c, err = f.Resolve("local")
	if err != nil || c.GRPC != "http://127.0.0.1:9900" {
		t.Errorf("named: %+v %v", c, err)
	}
	var nf *NotFoundError
	if _, err := f.Resolve("nope"); !errors.As(err, &nf) {
		t.Errorf("missing: %v", err)
	}
	if _, err := (File{}).Resolve(""); !errors.Is(err, ErrNoContext) {
		t.Errorf("none: %v", err)
	}
}

func TestLoadRefusesBadFiles(t *testing.T) {
	for name, body := range map[string]string{
		"unknown key":     "contexts: []\ntoken: tlsc_x\n",
		"twice":           "contexts:\n  - name: a\n    grpc: https://a\n  - name: a\n    grpc: https://b\n",
		"no name":         "contexts:\n  - grpc: https://a\n",
		"plain http":      "contexts:\n  - name: a\n    grpc: http://example.com:9900\n",
		"not yaml at all": "contexts: [",
		"bad storage":     "contexts:\n  - name: a\n    grpc: https://a\n    storage: cloud\n",
		"bad name":        "contexts:\n  - name: ../a\n    grpc: https://a\n",
		"empty alias":     "aliases:\n  x: []\n",
	} {
		if _, err := Load(write(t, body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	f, err := Load(filepath.Join(t.TempDir(), "missing.yaml"))
	if err != nil || len(f.Contexts) != 0 {
		t.Errorf("a missing file is an empty config: %+v %v", f, err)
	}
}

func TestDir(t *testing.T) {
	d, err := Dir(func(k string) string {
		if k == "XDG_CONFIG_HOME" {
			return "/x"
		}
		return ""
	})
	if err != nil || d != filepath.Join("/x", "telescope") {
		t.Errorf("XDG: %s %v", d, err)
	}
	d, err = Dir(func(k string) string {
		if k == "HOME" {
			return "/home/a"
		}
		return ""
	})
	if err != nil || d != filepath.Join("/home/a", ".config", "telescope") {
		t.Errorf("HOME: %s %v", d, err)
	}
}
