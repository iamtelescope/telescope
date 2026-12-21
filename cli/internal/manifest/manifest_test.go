package manifest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
)

func doc(t *testing.T, dir, body string) Document {
	t.Helper()
	docs, err := Parse([]byte(body), "test.yaml", dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 1 {
		t.Fatalf("%d documents", len(docs))
	}
	return docs[0]
}

const head = "apiVersion: telescope/v1\nkind: Connection\nmetadata: {slug: prod}\nspec:\n  name: Prod\n"

func env(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

func TestSecretReferences(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ch.key"), []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "id"), []byte("ssh-key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "id"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	vars := env(map[string]string{"TELESCOPE_SECRET_CH": "from-env", "AWS_SECRET_ACCESS_KEY": "aws", "TELESCOPE_TOKEN": "tlsc_x", "CH_PASS": "allowed"})
	cases := []struct {
		name   string
		secret string
		refs   Refs
		want   string
		fails  string
	}{
		{name: "env", secret: "{env: TELESCOPE_SECRET_CH}", want: "from-env"},
		{name: "file", secret: "{file: ch.key}", want: "from-file"},
		{name: "plain value", secret: "s3cret", fails: "written as a reference"},
		{name: "other variable", secret: "{env: AWS_SECRET_ACCESS_KEY}", fails: "is not allowed"},
		{name: "the token", secret: "{env: TELESCOPE_TOKEN}", fails: "is not allowed"},
		{name: "the bare prefix", secret: "{env: TELESCOPE_SECRET_}", fails: "is not allowed"},
		{name: "allowed by glob", secret: "{env: CH_PASS}", refs: Refs{AllowEnv: []string{"CH_*"}}, want: "allowed"},
		{name: "unset", secret: "{env: TELESCOPE_SECRET_NONE}", fails: "not set"},
		{name: "parent", secret: "{file: ../x}", fails: "leaves the directory"},
		{name: "absolute", secret: "{file: " + filepath.Join(outside, "id") + "}", fails: "outside the directory"},
		{name: "symlink out", secret: "{file: link}", fails: "outside the directory"},
		{name: "allowed dir", secret: "{file: " + filepath.Join(outside, "id") + "}", refs: Refs{AllowDirs: []string{outside}}, want: "ssh-key"},
		{name: "clear", secret: "{clear: true}", want: ""},
		{name: "null is not clear", secret: "null", fails: "written as a reference"},
		{name: "two keys", secret: "{env: TELESCOPE_SECRET_CH, file: ch.key}", fails: "written as a reference"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := doc(t, dir, head+"  clickhouse:\n    host: ch\n    password: "+c.secret+"\n")
			refs := c.refs
			refs.Getenv, refs.Read = vars, true
			var conn telescopev1.Connection
			got, err := Decode(d, &conn, refs)
			if c.fails != "" {
				if err == nil || !strings.Contains(err.Error(), c.fails) {
					t.Fatalf("err = %v, want %q", err, c.fails)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if conn.GetClickhouse().GetPassword() != c.want {
				t.Errorf("password = %q, want %q", conn.GetClickhouse().GetPassword(), c.want)
			}
			if conn.GetSlug() != "prod" || conn.GetName() != "Prod" {
				t.Errorf("slug, name = %q, %q", conn.GetSlug(), conn.GetName())
			}
			want := "clickhouse.host,clickhouse.password,name,slug"
			if strings.Join(got.Paths, ",") != want {
				t.Errorf("paths = %v, want %s", got.Paths, want)
			}
		})
	}
}

func TestDryRunReadsNoSecret(t *testing.T) {
	d := doc(t, t.TempDir(), head+"  clickhouse:\n    password: {file: missing.key}\n")
	var conn telescopev1.Connection
	got, err := Decode(d, &conn, Refs{Getenv: env(nil)})
	if err == nil || !strings.Contains(err.Error(), "cannot read the file") {
		t.Fatalf("a missing file is still checked: %v", err)
	}
	d = doc(t, t.TempDir(), head+"  clickhouse:\n    password: {env: TELESCOPE_SECRET_SET}\n")
	got, err = Decode(d, &conn, Refs{Getenv: func(string) string { t.Fatal("a dry run read the variable"); return "" }})
	if err != nil {
		t.Fatal(err)
	}
	if conn.GetClickhouse().GetPassword() != "" || len(got.Secrets) != 1 || got.Secrets[0] != "clickhouse.password" {
		t.Errorf("password %q, secrets %v", conn.GetClickhouse().GetPassword(), got.Secrets)
	}
}

func TestStrictParsing(t *testing.T) {
	cases := map[string]string{
		head + "  colour: blue\n":                                "colour: unknown field; a newer telescopectl may know it",
		head + "  name: Again\n":                                 "already defined",
		head + "  etag: abc\n":                                   "set by the server",
		head + "  password_set: true\n":                          "unknown field",
		head + "  clickhouse:\n    password_set: true\n":         "set by the server",
		"apiVersion: v2\nkind: Connection\n":                     "apiVersion must be telescope/v1",
		"apiVersion: telescope/v1\nkind: Connection\nextra: 1\n": "unknown top-level field",
	}
	for body, want := range cases {
		docs, err := Parse([]byte(body), "test.yaml", t.TempDir())
		if err == nil {
			var conn telescopev1.Connection
			_, err = Decode(docs[0], &conn, Refs{Getenv: env(nil), Read: true})
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
		}
	}
}

func TestParseErrorsDoNotRepeatTheInput(t *testing.T) {
	const canary = "canary-7f3a"
	cases := map[string]string{
		"{\"" + canary + "\": 1}\n":                     "line 1: unknown top-level field",
		"apiVersion: telescope/v1\n" + canary + ": x\n": "line 2: unknown top-level field",
		canary + "\n":        "line 1: a manifest is a mapping",
		"- " + canary + "\n": "line 1: a manifest is a mapping",
		"apiVersion: telescope/v1\napiVersion: " + canary:                      "line 2: a key is already defined",
		"apiVersion: telescope/v1\nkind: [" + canary + "\n":                    "test.yaml: ",
		"apiVersion: telescope/v1\nkind: \"" + canary + "\\q":                  "test.yaml: ",
		"apiVersion: telescope/v1\nmetadata: {[" + canary + "]: 1}\nkind: C\n": "test.yaml",
	}
	for body, want := range cases {
		_, err := Parse([]byte(body), "test.yaml", t.TempDir())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", body, err, want)
			continue
		}
		if strings.Contains(err.Error(), canary) {
			t.Errorf("%q: the error repeats the input: %v", body, err)
		}
	}
}

func TestEncodeGivesAManifest(t *testing.T) {
	conn := &telescopev1.Connection{
		Slug: "prod", Uid: "u", Name: "Prod", Etag: "e", Permissions: []string{"read"},
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Host: "ch", Password: "never", PasswordSet: true}},
	}
	d, err := Encode("Connection", conn, []string{"slug"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Metadata["slug"] != "prod" || d.Spec["slug"] != nil {
		t.Errorf("metadata %v", d.Metadata)
	}
	for _, k := range []string{"uid", "etag", "permissions"} {
		if _, ok := d.Spec[k]; ok {
			t.Errorf("spec has the output field %s", k)
		}
	}
	ch := d.Spec["clickhouse"].(map[string]any)
	if _, ok := ch["password"]; ok {
		t.Error("spec has the password")
	}
	if _, ok := ch["password_set"]; ok {
		t.Error("spec has password_set")
	}
	var back telescopev1.Connection
	if _, err := Decode(d, &back, Refs{Getenv: env(nil), Read: true}); err != nil {
		t.Errorf("a manifest from Encode does not decode: %v", err)
	}
}

func TestADirectoryIsReadWithoutFollowingLinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "key.yaml")
	if err := os.WriteFile(secret, []byte("token: s3cret-canary\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile(filepath.Join(dir, "a.yaml"), []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "check.yaml")); err != nil {
		t.Skip(err)
	}
	_, err := Read(".", nil)
	if err == nil || strings.Contains(err.Error(), "s3cret-canary") || !strings.Contains(err.Error(), "does not follow links") {
		t.Fatalf("got %v", err)
	}
}

func TestAnInputPathIsReadOnlyBelowTheWorkingDirectoryWithoutLinks(t *testing.T) {
	const canary = "CANARY-KIND-7f3a"
	external := "apiVersion: telescope/v1\nkind: " + canary + "\nmetadata:\n  slug: s\nspec: {}\n"
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Join(outside, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"check.yaml", filepath.Join("nested", "check.yaml")} {
		if err := os.WriteFile(filepath.Join(outside, f), []byte(external), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	work := t.TempDir()
	t.Chdir(work)
	if err := os.MkdirAll(filepath.Join("repo", "plain"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("repo", "plain", "good.yaml"), []byte(head), 0o600); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{
		filepath.Join("repo", "linked"):    outside,
		filepath.Join("repo", "file.yaml"): filepath.Join(outside, "check.yaml"),
	}
	for link, target := range links {
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
	}
	for _, path := range []string{
		"repo/linked",
		"repo/linked/",
		"repo/linked/.",
		"repo/linked/check.yaml",
		"repo/linked/nested",
		"repo/linked/nested/check.yaml",
		"repo/plain/../linked/check.yaml",
		"repo/file.yaml",
		filepath.Join(outside, "check.yaml"),
		outside,
		"../" + filepath.Base(outside) + "/check.yaml",
	} {
		_, err := Read(filepath.FromSlash(path), nil)
		if err == nil {
			t.Errorf("%s: read a manifest outside the working directory", path)
			continue
		}
		if strings.Contains(err.Error(), canary) {
			t.Errorf("%s: the error shows the external file: %v", path, err)
		}
	}
	for _, path := range []string{"repo/plain", "repo/plain/", "repo/plain/good.yaml", filepath.Join(work, "repo", "plain", "good.yaml"), "."} {
		if path == "." {
			if err := os.Remove(filepath.Join("repo", "linked")); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join("repo", "file.yaml")); err != nil {
				t.Fatal(err)
			}
			t.Chdir(filepath.Join(work, "repo", "plain"))
		}
		docs, err := Read(filepath.FromSlash(path), nil)
		if err != nil || len(docs) != 1 {
			t.Errorf("%s: %d documents, err %v", path, len(docs), err)
		}
	}
}
