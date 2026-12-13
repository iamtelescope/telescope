package renderers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"testing"

	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
)

type argSignature struct {
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

type signature struct {
	Name string         `json:"name"`
	Args []argSignature `json:"args"`
}

func loadSignatures(t *testing.T) (int, []signature) {
	t.Helper()
	_, filename, _, _ := runtime.Caller(0)
	path := filepath.Join(filepath.Dir(filename), "..", "..", "..", "..", "..", "tests-data", "renderers", "signatures.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var fixture struct {
		MaxPerColumn int         `json:"max_per_column"`
		Renderers    []signature `json:"renderers"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return fixture.MaxPerColumn, fixture.Renderers
}

func TestSignatures(t *testing.T) {
	max, want := loadSignatures(t)
	if max != MaxPerColumn {
		t.Errorf("max_per_column = %d, MaxPerColumn = %d", max, MaxPerColumn)
	}
	var names, wantNames []string
	for _, r := range all() {
		names = append(names, r.Name())
	}
	reg := Registry()
	for _, w := range want {
		wantNames = append(wantNames, w.Name)
		r := reg.Get(w.Name)
		if r == nil {
			t.Errorf("renderer %q from signatures.json is not registered", w.Name)
			continue
		}
		got := signature{Name: r.Name(), Args: []argSignature{}}
		for _, a := range r.ArgSchema() {
			got.Args = append(got.Args, argSignature{Type: string(a.Type), Required: a.Required})
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("renderer %q\n  got:  %+v\n  want: %+v", w.Name, got, w)
		}
	}
	sort.Strings(names)
	sort.Strings(wantNames)
	if !reflect.DeepEqual(names, wantNames) {
		t.Errorf("registered %v, signatures.json lists %v", names, wantNames)
	}
}

func TestOneRendererPerColumn(t *testing.T) {
	parsed, err := flycols.Parse("msg as m|hl|href('x')", flycols.Capabilities{Transformers: true, Renderers: true})
	if err != nil {
		t.Fatal(err)
	}
	diags := Registry().GetDiagnose()(parsed[0], parsed[0].Renderers)
	if len(diags) != 1 || diags[0].Code != CodeChainLong {
		t.Fatalf("diagnostics = %+v", diags)
	}
	if diags[0].Range.Start != 12 || diags[0].Range.End != 16 {
		t.Errorf("range = %+v, want the second renderer's name", diags[0].Range)
	}
}
