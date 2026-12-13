package transformers

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"
	"time"

	flycols "github.com/iamtelescope/flyql/golang/v2/columns"
)

func testDataDir() string {
	_, filename, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(filename), "..", "..", "..", "..", "..", "tests-data", "transformers")
}

func loadFixture(t *testing.T, name string, out any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(testDataDir(), name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(out); err != nil {
		t.Fatalf("decode %s: %v", name, err)
	}
}

type argSignature struct {
	Type     string `json:"type"`
	Required bool   `json:"required"`
}

type signature struct {
	Name       string         `json:"name"`
	InputType  string         `json:"input_type"`
	OutputType string         `json:"output_type"`
	Args       []argSignature `json:"args"`
}

func TestSignatures(t *testing.T) {
	var fixture struct {
		Transformers []signature `json:"transformers"`
	}
	loadFixture(t, "signatures.json", &fixture)

	want := map[string]signature{}
	for _, s := range fixture.Transformers {
		want[s.Name] = s
	}
	for _, name := range Names() {
		if _, ok := want[name]; !ok {
			t.Errorf("transformer %q is registered but missing from signatures.json", name)
		}
	}
	for name, w := range want {
		tr := Get(name)
		if tr == nil {
			t.Errorf("transformer %q from signatures.json is not registered", name)
			continue
		}
		got := signature{
			Name:       tr.Name(),
			InputType:  string(tr.InputType()),
			OutputType: string(tr.OutputType()),
			Args:       []argSignature{},
		}
		for _, a := range tr.ArgSchema() {
			got.Args = append(got.Args, argSignature{Type: string(a.Type), Required: a.Required})
		}
		if !reflect.DeepEqual(got, w) {
			t.Errorf("transformer %q\n  got:  %+v\n  want: %+v", name, got, w)
		}
	}
}

func TestSharedApplyCases(t *testing.T) {
	var fixture struct {
		Tests []struct {
			Name     string `json:"name"`
			Column   string `json:"column"`
			Value    any    `json:"value"`
			Expected any    `json:"expected"`
			Only     string `json:"only"`
		} `json:"tests"`
	}
	loadFixture(t, "apply.json", &fixture)

	for _, c := range fixture.Tests {
		if c.Only != "" && c.Only != "server" {
			continue
		}
		t.Run(c.Name, func(t *testing.T) {
			cols, err := flycols.Parse(c.Column, flycols.Capabilities{Transformers: true, Renderers: true})
			if err != nil {
				t.Fatalf("parse %q: %v", c.Column, err)
			}
			if len(cols) != 1 {
				t.Fatalf("parse %q: %d columns, want 1", c.Column, len(cols))
			}
			got := ApplyChain(cols[0].Transformers, c.Value)
			gotJSON, err := json.Marshal(got)
			if err != nil {
				t.Fatalf("marshal result %#v: %v", got, err)
			}
			wantJSON, _ := json.Marshal(c.Expected)
			if !bytes.Equal(gotJSON, wantJSON) {
				t.Fatalf("%s on %#v\n  got:  %s\n  want: %s", c.Column, c.Value, gotJSON, wantJSON)
			}
		})
	}
}

func TestTypeOfServerValues(t *testing.T) {
	cases := []struct {
		value any
		want  string
	}{
		{uint64(1), "number"},
		{int8(1), "number"},
		{time.Unix(0, 0), "string"},
		{[]byte("x"), "string"},
		{map[string]any{}, "object"},
	}
	for _, c := range cases {
		if got := Get("type").Apply(c.value, nil); got != c.want {
			t.Errorf("type(%#v) = %v, want %s", c.value, got, c.want)
		}
	}
}

func TestSQL(t *testing.T) {
	cases := []struct {
		tr, dialect string
		args        []any
		want        string
	}{
		{"lower", "clickhouse", nil, "lower(c)"},
		{"lower", "starrocks", nil, "LOWER(c)"},
		{"upper", "clickhouse", nil, "upper(c)"},
		{"upper", "starrocks", nil, "UPPER(c)"},
		{"split", "clickhouse", nil, "splitByChar(',', c)"},
		{"split", "clickhouse", []any{"::"}, "splitByString('::', c)"},
		{"split", "clickhouse", []any{"'"}, `splitByChar('\'', c)`},
		{"split", "starrocks", []any{"|"}, "SPLIT(c, '|')"},
	}
	for _, c := range cases {
		if got := Get(c.tr).SQL(c.dialect, "c", c.args); got != c.want {
			t.Errorf("%s SQL(%s, %v) = %q, want %q", c.tr, c.dialect, c.args, got, c.want)
		}
	}
}
