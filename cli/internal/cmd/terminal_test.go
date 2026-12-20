package cmd

import (
	"encoding/csv"
	"strings"
	"testing"
)

func TestAnExportToATerminalShowsNoControlBytes(t *testing.T) {
	var b strings.Builder
	w := &terminalWriter{w: &b}
	_, _ = w.Write([]byte("a,\x1b[31mred"))
	_, _ = w.Write([]byte("\x1b[0m\nb,=1+1\n"))
	_, _ = w.Write([]byte("tail\x07"))
	w.Flush()
	want := "a,\\e[31mred\\e[0m\nb,=1+1\ntail\\x07"
	if b.String() != want {
		t.Fatalf("got %q, want %q", b.String(), want)
	}
}

func TestASpreadsheetExportRunsNoFormula(t *testing.T) {
	var b strings.Builder
	w := &csvWriter{w: csv.NewWriter(&b), spreadsheet: true}
	if err := w.header([]logColumn{{Name: "=HYPERLINK(1)"}, {Name: "msg"}}); err != nil {
		t.Fatal(err)
	}
	if err := w.row(logRow{LogTime: "2026-01-01T00:00:00Z", Values: map[string]any{"=HYPERLINK(1)": "-2", "msg": "=1+1"}}); err != nil {
		t.Fatal(err)
	}
	w.w.Flush()
	want := "log_time,'=HYPERLINK(1),msg\n2026-01-01T00:00:00Z,'-2,'=1+1\n"
	if b.String() != want {
		t.Fatalf("got %q", b.String())
	}
}

func TestASpreadsheetCellThatMayStartAFormulaGetsAnApostrophe(t *testing.T) {
	cases := map[string]string{
		"=1+1":         "'=1+1",
		"\n=1+1":       "'\n=1+1",
		"\r=1+1":       "'\r=1+1",
		"\t=1+1":       "'\t=1+1",
		" =1+1":        "' =1+1",
		"\u3000=1+1":   "'\u3000=1+1",
		"\uFF1D1+1":    "'\uFF1D1+1",
		"\uFF0B1":      "'\uFF0B1",
		"\uFF0D1":      "'\uFF0D1",
		"\uFF20A1":     "'\uFF20A1",
		"@A1":          "'@A1",
		"\n":           "'\n",
		"plain":        "plain",
		"a=1":          "a=1",
		" plain":       " plain",
		"":             "",
		"\u00e9=1":     "\u00e9=1",
		"\"quoted\",x": "\"quoted\",x",
	}
	for in, want := range cases {
		if got := spreadsheetCell(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestASpreadsheetExportKeepsEveryCellWhole(t *testing.T) {
	var b strings.Builder
	w := &csvWriter{w: csv.NewWriter(&b), spreadsheet: true}
	cols := []logColumn{{Name: "\n=head"}, {Name: "msg"}}
	if err := w.header(cols); err != nil {
		t.Fatal(err)
	}
	if err := w.row(logRow{LogTime: "t", Values: map[string]any{"\n=head": "a,\"b\"\n=c", "msg": "\uFF1D1+1"}}); err != nil {
		t.Fatal(err)
	}
	w.w.Flush()
	got, err := csv.NewReader(strings.NewReader(b.String())).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{{"log_time", "'\n=head", "msg"}, {"t", "a,\"b\"\n=c", "'\uFF1D1+1"}}
	if len(got) != 2 || strings.Join(got[0], "|") != strings.Join(want[0], "|") || strings.Join(got[1], "|") != strings.Join(want[1], "|") {
		t.Fatalf("got %q, want %q", got, want)
	}
}
