package output

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"google.golang.org/protobuf/types/known/structpb"
)

func TestSanitizeEscapesTerminalControls(t *testing.T) {
	cases := map[string]string{
		"plain":                 "plain",
		"red \x1b[31mtext":      `red \e[31mtext`,
		"over\rwrite":           `over\rwrite`,
		"a\nb":                  `a\nb`,
		"tab\tok":               "tab\tok",
		"bell\a":                `bell\x07`,
		"c1 \u009b31m":          `c1 \x9b31m`,
		"bidi \u202eevil":       `bidi \u202eevil`,
		"bad \xff byte":         `bad \xff byte`,
		"del \x7f":              `del \x7f`,
		"unicode ünïcödé ok 日本": "unicode ünïcödé ok 日本",
	}
	for in, want := range cases {
		if got := Sanitize(in, false); got != want {
			t.Errorf("Sanitize(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Sanitize("a\nb\x1b", true); got != "a\nb\\e" {
		t.Errorf("keepNewlines: got %q", got)
	}
}

func TestGenericKeepsBigIntegers(t *testing.T) {
	v, err := Generic(map[string]any{"big": json.Number("18446744073709551615"), "small": 3, "float": 1.5})
	if err != nil {
		t.Fatal(err)
	}
	m := v.(map[string]any)
	if b, ok := m["big"].(*big.Int); !ok || b.String() != "18446744073709551615" {
		t.Errorf("big = %#v", m["big"])
	}
	if m["small"] != 3 || m["float"] != 1.5 {
		t.Errorf("got %#v", m)
	}
}

func TestGenericUsesProtoFieldNames(t *testing.T) {
	s, _ := structpb.NewStruct(map[string]any{"a": "b"})
	v, err := Generic(s)
	if err != nil {
		t.Fatal(err)
	}
	if v.(map[string]any)["a"] != "b" {
		t.Errorf("got %#v", v)
	}
}

func newPrinter(format string) (*Printer, *bytes.Buffer, *bytes.Buffer) {
	var out, errOut bytes.Buffer
	return &Printer{Out: &out, Err: &errOut, Opts: Options{Format: format}}, &out, &errOut
}

func TestJSONEnvelope(t *testing.T) {
	p, out, _ := newPrinter(FormatJSON)
	err := p.Result(Result{Data: map[string]any{"msg": "x\u0085y\x1b"}, Next: [][]string{{"telescopectl", "a b"}}})
	if err != nil {
		t.Fatal(err)
	}
	var env map[string]any
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if strings.ContainsRune(out.String(), 0x85) || strings.ContainsRune(out.String(), 0x1b) {
		t.Errorf("control characters reach the output: %q", out)
	}
	if env["data"].(map[string]any)["msg"] != "x\u0085y\x1b" {
		t.Errorf("the value changed: %#v", env["data"])
	}
	next := env["next"].([]any)[0].([]any)
	if next[1] != "a b" {
		t.Errorf("next must stay an argv array: %#v", next)
	}
}

func TestEmptyNextIsAnArray(t *testing.T) {
	p, out, _ := newPrinter(FormatJSON)
	if err := p.Result(Result{Data: map[string]any{}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"next": []`) {
		t.Errorf("next must be [] when empty: %s", out)
	}
}

func TestErrorEnvelopeGoesToStdout(t *testing.T) {
	p, out, errOut := newPrinter(FormatJSON)
	if err := p.Error(&Error{Code: "not_found", Message: "gone"}, nil); err != nil {
		t.Fatal(err)
	}
	if errOut.Len() != 0 || !strings.Contains(out.String(), `"code": "not_found"`) {
		t.Errorf("out=%q err=%q", out, errOut)
	}
	if strings.Contains(out.String(), `"data"`) {
		t.Errorf("an error envelope has no data: %s", out)
	}
}

func TestTableEscapesAndPicksColumns(t *testing.T) {
	p, out, _ := newPrinter(FormatTable)
	view := &View{Columns: []Column{{Header: "NAME", Path: "name"}, {Header: "KIND", Path: "spec.kind"}, {Header: "EXTRA", Path: "extra", Wide: true}}, Name: "name"}
	data := List{Items: []any{
		map[string]any{"name": "a\x1b[2J", "spec": map[string]any{"kind": "clickhouse"}, "extra": "x"},
	}}
	if err := p.Result(Result{Data: data, View: view}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.Contains(got, "\x1b") || !strings.Contains(got, `a\e[2J`) || !strings.Contains(got, "clickhouse") || strings.Contains(got, "EXTRA") {
		t.Errorf("table:\n%s", got)
	}
	p, out, _ = newPrinter(FormatWide)
	_ = p.Result(Result{Data: data, View: view})
	if !strings.Contains(out.String(), "EXTRA") {
		t.Errorf("wide shows the wide columns:\n%s", out)
	}
	p, out, _ = newPrinter(FormatName)
	_ = p.Result(Result{Data: data, View: view})
	if out.String() != "a\\e[2J\n" {
		t.Errorf("name: %q", out)
	}
}

func TestFieldsKeepOnlyWhatIsAsked(t *testing.T) {
	p, out, _ := newPrinter(FormatJSON)
	p.Opts.Fields = []string{"name", "spec.kind"}
	data := List{Items: []any{map[string]any{"name": "a", "secretish": "no", "spec": map[string]any{"kind": "k", "other": 1}}}, NextPageToken: "t"}
	if err := p.Result(Result{Data: data}); err != nil {
		t.Fatal(err)
	}
	var env struct {
		Data struct {
			Items []map[string]any `json:"items"`
			Next  string           `json:"next_page_token"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	item := env.Data.Items[0]
	if len(item) != 2 || item["name"] != "a" || item["spec"].(map[string]any)["kind"] != "k" || len(item["spec"].(map[string]any)) != 1 {
		t.Errorf("item = %#v", item)
	}
	if env.Data.Next != "t" {
		t.Errorf("the page token is kept: %#v", env.Data)
	}
}

func TestJQRunsOverTheEnvelope(t *testing.T) {
	p, out, _ := newPrinter(FormatTable)
	p.Opts.JQ = ".data.items[].name"
	data := List{Items: []any{map[string]any{"name": "a"}, map[string]any{"name": "b"}}}
	if err := p.Result(Result{Data: data}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "a\nb\n" {
		t.Errorf("got %q", out)
	}
	p, out, _ = newPrinter(FormatTable)
	p.Opts.JQ = ".data.n"
	if err := p.Result(Result{Data: map[string]any{"n": new(big.Int).Lsh(big.NewInt(1), 70)}}); err != nil {
		t.Fatal(err)
	}
	if out.String() != "1180591620717411303424\n" {
		t.Errorf("big integers survive jq: %q", out)
	}
	if _, err := CompileJQ(".data["); err == nil {
		t.Error("a broken expression is refused")
	}
}

func TestJQEscapesStringsOnlyOnATerminal(t *testing.T) {
	p, out, _ := newPrinter(FormatTable)
	p.Opts.JQ = ".data.s"
	_ = p.Result(Result{Data: map[string]any{"s": "x\x1by"}})
	if out.String() != "x\x1by\n" {
		t.Errorf("a pipe gets the raw string: %q", out)
	}
	p, out, _ = newPrinter(FormatTable)
	p.Opts.JQ = ".data.s"
	p.Opts.TTY = true
	_ = p.Result(Result{Data: map[string]any{"s": "x\x1by"}})
	if out.String() != "x\\ey\n" {
		t.Errorf("a terminal gets it escaped: %q", out)
	}
}

func TestNDJSONWritesOneItemPerLine(t *testing.T) {
	p, out, _ := newPrinter(FormatNDJSON)
	_ = p.Result(Result{Data: List{Items: []any{map[string]any{"a": 1}, map[string]any{"a": 2}}}})
	if out.String() != "{\"a\":1}\n{\"a\":2}\n" {
		t.Errorf("got %q", out)
	}
}

func TestCommandQuotesForTheShell(t *testing.T) {
	got := Command([]string{"telescopectl", "logs", "query", "level='error' and x", "--yes"})
	if got != `telescopectl logs query 'level='\''error'\'' and x' --yes` {
		t.Errorf("got %s", got)
	}
}
