package cmd

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"

	_ "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	rpcpkg "github.com/iamtelescope/telescope/cli/internal/rpc"
)

func testRoot(t *testing.T) *cobra.Command {
	t.Helper()
	var out, errOut bytes.Buffer
	root, _ := NewRoot(&Env{In: strings.NewReader(""), Out: &out, Err: &errOut, Getenv: func(string) string { return "" }})
	return root
}

func allCommands(root *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	walk(root, func(c *cobra.Command) { out = append(out, c) })
	return out
}

func publicRPCs(t *testing.T) []string {
	t.Helper()
	var out []string
	protoregistry.GlobalFiles.RangeFilesByPackage("telescope.v1", func(fd protoreflect.FileDescriptor) bool {
		services := fd.Services()
		for i := range services.Len() {
			s := services.Get(i)
			methods := s.Methods()
			for j := range methods.Len() {
				out = append(out, string(s.FullName())+"/"+string(methods.Get(j).Name()))
			}
		}
		return true
	})
	if len(out) == 0 {
		t.Fatal("no RPCs found in telescope.v1")
	}
	slices.Sort(out)
	return out
}

func TestEveryRPCHasACommandOrAReason(t *testing.T) {
	root := testRoot(t)
	called := map[string]string{}
	for _, c := range allCommands(root) {
		for _, rpc := range strings.Split(c.Annotations[annotationRPC], ",") {
			if rpc != "" {
				called[rpc] = c.CommandPath()
			}
		}
	}
	known := map[string]bool{}
	for _, rpc := range publicRPCs(t) {
		known[rpc] = true
		_, isPending := Pending[rpc]
		_, isAPIOnly := APIOnly[rpc]
		cmd, isCalled := called[rpc]
		switch {
		case isCalled && (isPending || isAPIOnly):
			t.Errorf("%s is called by %q but is still listed in Pending or APIOnly", rpc, cmd)
		case !isCalled && !isPending && !isAPIOnly:
			t.Errorf("%s has no command: add one, or list it in Pending (with its step) or APIOnly (with why)", rpc)
		case isPending && isAPIOnly:
			t.Errorf("%s is both Pending and APIOnly", rpc)
		}
	}
	for rpc, cmd := range called {
		if !known[rpc] {
			t.Errorf("%q calls %s, which is not a public RPC", cmd, rpc)
		}
	}
	for _, list := range []map[string]string{Pending, APIOnly} {
		for rpc, why := range list {
			if !known[rpc] {
				t.Errorf("%s is listed but is not a public RPC", rpc)
			}
			if strings.TrimSpace(why) == "" {
				t.Errorf("%s is listed without a reason", rpc)
			}
		}
	}
}

func TestResourcesUseTheCommonVerbs(t *testing.T) {
	root := testRoot(t)
	for _, c := range allCommands(root) {
		if c.Annotations[annotationResource] != "true" {
			continue
		}
		for _, sub := range c.Commands() {
			if slices.Contains(VerbSynonyms, sub.Name()) {
				t.Errorf("%s: use one of %v, not %q", c.CommandPath(), Verbs, sub.Name())
			}
			if len(sub.Aliases) > 0 {
				t.Errorf("%s: verbs have no aliases, got %v", sub.CommandPath(), sub.Aliases)
			}
		}
	}
}

func TestShortNamesAreUniqueAndOnlyForResources(t *testing.T) {
	root := testRoot(t)
	names := map[string]bool{}
	for _, c := range root.Commands() {
		names[c.Name()] = true
	}
	seen := map[string]string{}
	for resource, short := range ShortNames {
		if other, ok := seen[short]; ok {
			t.Errorf("short name %q is given to %s and %s", short, other, resource)
		}
		seen[short] = resource
		if names[short] {
			t.Errorf("short name %q is also the name of a command", short)
		}
	}
	for _, c := range allCommands(root) {
		if len(c.Aliases) == 0 {
			continue
		}
		want, ok := ShortNames[c.Name()]
		if c.Annotations[annotationResource] != "true" || !ok || !slices.Equal(c.Aliases, []string{want}) {
			t.Errorf("%s has aliases %v; only resources have aliases, and only their short name from ShortNames", c.CommandPath(), c.Aliases)
		}
	}
}

func TestShortNamesAreTheAgreedOnes(t *testing.T) {
	want := map[string]string{"connection": "conn", "source": "src", "serviceaccount": "sa", "guardrails": "gr"}
	for resource, short := range want {
		if ShortNames[resource] != short {
			t.Errorf("a released short name cannot change: %s must stay %q, got %q", resource, short, ShortNames[resource])
		}
	}
}

func TestTheCLIDoesNotImportTheServer(t *testing.T) {
	moduleRoot := filepath.Join("..", "..")
	gomod, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(gomod), "iamtelescope/telescope/server") {
		t.Error("go.mod of the CLI names the server module; the CLI depends only on api")
	}
	fset := token.NewFileSet()
	err = filepath.WalkDir(moduleRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range f.Imports {
			p := strings.Trim(imp.Path.Value, `"`)
			if strings.HasPrefix(p, "github.com/iamtelescope/telescope/") &&
				!strings.HasPrefix(p, "github.com/iamtelescope/telescope/api/") &&
				!strings.HasPrefix(p, "github.com/iamtelescope/telescope/cli/") {
				t.Errorf("%s imports %s; the CLI may import only api and itself", path, p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestErrorCodesAreStable(t *testing.T) {
	codes := ErrorCodes()
	for _, want := range []string{"usage", "login_required", "confirmation_required", "not_found", "unauthenticated", "etag_mismatch", "data_source_error"} {
		if !slices.Contains(codes, want) {
			t.Errorf("error code %q is gone; codes are never removed", want)
		}
	}
	raw, _ := json.Marshal(codes)
	if bytes.ContainsAny(raw, "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		t.Errorf("error codes are lower snake case: %s", raw)
	}
}

func TestEverySecretInputHasASafeInput(t *testing.T) {
	root := testRoot(t)
	covered := 0
	for _, c := range allCommands(root) {
		method := c.Annotations[annotationRPC]
		if method == "" || strings.Contains(method, ",") {
			continue
		}
		md, err := rpcpkg.Method(method)
		if err != nil {
			t.Fatal(err)
		}
		fields := strings.Split(c.Annotations[annotationFields], ",")
		for _, f := range fields {
			flag, path, ok := strings.Cut(f, "=")
			if !ok {
				continue
			}
			chain, err := resolve(md.Input(), path)
			if err != nil {
				t.Errorf("%s --%s: %v", c.CommandPath(), flag, err)
				continue
			}
			if rpcpkg.InputOnly(chain[len(chain)-1]) {
				t.Errorf("%s --%s takes the secret %s as a value in argv", c.CommandPath(), flag, path)
			}
		}
		inputs := map[string]string{}
		for _, in := range strings.Split(c.Annotations[annotationInputs], ",") {
			if flag, path, ok := strings.Cut(in, "="); ok {
				inputs[path] = flag
				for _, suffix := range []string{"-stdin", "-file"} {
					if c.Flags().Lookup(flag+suffix) == nil {
						t.Errorf("%s: the secret %s has no --%s%s", c.CommandPath(), path, flag, suffix)
					}
				}
				if c.Flags().Lookup(flag) != nil {
					t.Errorf("%s --%s takes the secret %s as a value in argv", c.CommandPath(), flag, path)
				}
			}
		}
		mutates := strings.Contains(method, "/Create") || strings.Contains(method, "/Update") || strings.Contains(method, "/Test")
		if !mutates || c.Name() == "unmanage" {
			continue
		}
		for _, path := range rpcpkg.InputSecretPaths(md.Input()) {
			if _, ok := inputs[path]; !ok {
				t.Errorf("%s sends %s, but has no --*-stdin and --*-file flags for it", c.CommandPath(), path)
				continue
			}
			covered++
		}
	}
	if covered < 7 {
		t.Errorf("only %d secret inputs are covered by commands; the API has at least seven", covered)
	}
}

func TestIssuedSecretsNeedAFlag(t *testing.T) {
	root := testRoot(t)
	for _, c := range allCommands(root) {
		if c.Annotations[annotationSecret] != "true" {
			continue
		}
		for _, f := range []string{"show-secret", "secret-file"} {
			if c.Flags().Lookup(f) == nil {
				t.Errorf("%s returns a secret but has no --%s", c.CommandPath(), f)
			}
		}
		md, err := rpcpkg.Method(c.Annotations[annotationRPC])
		if err != nil {
			t.Fatal(err)
		}
		if !rpcpkg.IssuesSecret(md) {
			t.Errorf("%s is marked as returning a secret, but %s has no issues_secret option", c.CommandPath(), rpcpkg.Name(md))
		}
	}
	issuing := 0
	for _, md := range rpcpkg.Methods() {
		if !rpcpkg.IssuesSecret(md) {
			continue
		}
		issuing++
		if len(rpcpkg.OutputSecretPaths(md.Output())) == 0 {
			t.Errorf("%s issues a secret, but %s has no output_secret field", rpcpkg.Name(md), md.Output().FullName())
		}
		marked := false
		for _, c := range allCommands(root) {
			if c.Annotations[annotationSecret] != "true" {
				continue
			}
			for _, name := range strings.Split(c.Annotations[annotationRPC], ",") {
				if got, err := rpcpkg.Method(name); err == nil && got.FullName() == md.FullName() {
					marked = true
				}
			}
		}
		if !marked {
			t.Errorf("%s issues a secret, but no command with --show-secret and --secret-file calls it", rpcpkg.Name(md))
		}
	}
	if issuing < 4 {
		t.Errorf("only %d methods issue a secret; the proto option is lost", issuing)
	}
}
