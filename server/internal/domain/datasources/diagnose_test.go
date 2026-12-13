package datasources

import (
	"encoding/json"
	"strings"
	"testing"
)

var checkSchema = json.RawMessage(`{
	"time": {"type": "DateTime64(3)"},
	"level": {"type": "LowCardinality(String)", "values": "info,error"},
	"message": {"type": "String"},
	"labels": {"type": "Map(String, String)", "group_by": true},
	"body": {"type": "String", "jsonstring": true}
}`)

func diagnoseCH(in QueryCheck) []Diagnostic {
	src := SourceContext{Kind: "clickhouse", Columns: checkSchema, SeverityColumn: "level", SupportRawQuery: true, HasRawQueryPerm: true}
	return Diagnose(nil, src, in)
}

func one(t *testing.T, diags []Diagnostic, field, code string) Diagnostic {
	t.Helper()
	if len(diags) != 1 {
		t.Fatalf("want one diagnostic, got %+v", diags)
	}
	d := diags[0]
	if d.Field != field || d.Code != code {
		t.Fatalf("got %s/%s (%s), want %s/%s", d.Field, d.Code, d.Message, field, code)
	}
	return d
}

func wantRange(t *testing.T, d Diagnostic, start, end int) {
	t.Helper()
	if d.Range == nil || d.Range.Start != start || d.Range.End != end {
		t.Fatalf("range = %+v, want [%d,%d)", d.Range, start, end)
	}
}

func TestDiagnose_ValidInputHasNoDiagnostics(t *testing.T) {
	diags := diagnoseCH(QueryCheck{
		Query:   "level = 'error' and message|len > 3 and labels.app = 'api' and body.user.id = 5",
		Columns: "time, message|chars(10) as short|hl, labels.app, body.user",
		GroupBy: "labels.app",
	})
	if len(diags) != 0 {
		t.Fatalf("diagnostics = %+v", diags)
	}
}

func TestDiagnose_Query(t *testing.T) {
	d := one(t, diagnoseCH(QueryCheck{Query: "nope = 1"}), FieldQuery, "unknown_column")
	wantRange(t, d, 0, 4)

	d = one(t, diagnoseCH(QueryCheck{Query: "level = 'debug'"}), FieldQuery, "value_not_allowed")
	wantRange(t, d, 8, 15)

	d = one(t, diagnoseCH(QueryCheck{Query: "message = 'x"}), FieldQuery, CodeParseError)
	if d.Range == nil {
		t.Fatal("a query parse error has a position")
	}

	one(t, diagnoseCH(QueryCheck{Query: "message|chars(1) = 'x'"}), FieldQuery, "unknown_transformer")
}

func TestDiagnose_Columns(t *testing.T) {
	d := one(t, diagnoseCH(QueryCheck{Columns: "time, nope"}), FieldColumns, "unknown_column")
	wantRange(t, d, 6, 10)

	one(t, diagnoseCH(QueryCheck{Columns: "message|nope"}), FieldColumns, "unknown_transformer")
	one(t, diagnoseCH(QueryCheck{Columns: "message|chars"}), FieldColumns, "arg_count")
	one(t, diagnoseCH(QueryCheck{Columns: "message as m|nope"}), FieldColumns, "unknown_renderer")
	one(t, diagnoseCH(QueryCheck{Columns: "message as m|href"}), FieldColumns, "renderer_arg_count")
	one(t, diagnoseCH(QueryCheck{Columns: "message as m|hl|href('x')"}), FieldColumns, "RENDERER_CHAIN_NOT_ALLOWED")

	if got := diagnoseCH(QueryCheck{Columns: "message|len as size"}); len(got) != 0 {
		t.Fatalf("len works in the columns as in a query, got %v", got)
	}

	d = one(t, diagnoseCH(QueryCheck{Columns: "message|"}), FieldColumns, CodeParseError)
	wantRange(t, d, 7, 8)
	d = one(t, diagnoseCH(QueryCheck{Columns: "time, labels.'x"}), FieldColumns, CodeParseError)
	wantRange(t, d, 14, 15)
	for _, c := range []struct {
		text       string
		start, end int
	}{
		{"время, nope", 7, 11},
		{`"время".x, nope`, 11, 15},
		{`labels."ключ", nope`, 15, 19},
	} {
		ds := diagnoseCH(QueryCheck{Columns: c.text})
		last := ds[len(ds)-1]
		if last.Code != "unknown_column" {
			t.Fatalf("%s: got %+v", c.text, ds)
		}
		wantRange(t, last, c.start, c.end)
	}
	ds := diagnoseCH(QueryCheck{Columns: `"время".x`})
	wantRange(t, one(t, ds, FieldColumns, "unknown_column"), 0, 7)
}

func TestDiagnose_QueryLimits(t *testing.T) {
	d := one(t, diagnoseCH(QueryCheck{Query: strings.Repeat("level = 'info' or ", 512) + "level = 'info'"}), FieldQuery, CodeParseError)
	if !strings.Contains(d.Message, "maximum number of conditions") {
		t.Fatalf("got %+v", d)
	}
	if ds := diagnoseCH(QueryCheck{Query: strings.Repeat("level = 'info' or ", 511) + "level = 'info'"}); len(ds) != 0 {
		t.Fatalf("512 conditions are allowed, got %+v", ds)
	}

	d = one(t, diagnoseCH(QueryCheck{Query: "time > ago(1000000000s)"}), FieldQuery, CodeParseError)
	wantRange(t, d, 22, 23)
	one(t, diagnoseCH(QueryCheck{Query: "time > ago(999999999w)"}), FieldQuery, CodeParseError)
	d = one(t, diagnoseCH(QueryCheck{Query: "|upper = 'A'"}), FieldQuery, CodeParseError)
	wantRange(t, d, 0, 6)
}

func TestDiagnose_GroupBy(t *testing.T) {
	one(t, diagnoseCH(QueryCheck{GroupBy: "level, message"}), FieldGroupBy, CodeGroupColumnCount)
	one(t, diagnoseCH(QueryCheck{GroupBy: "level|upper"}), FieldGroupBy, CodeGroupColumnTransform)
	one(t, diagnoseCH(QueryCheck{GroupBy: "nope"}), FieldGroupBy, "unknown_column")

	d := one(t, diagnoseCH(QueryCheck{GroupBy: "message"}), FieldGroupBy, CodeGroupColumnNotAllowed)
	if want := "The column message is not allowed as a group column. This source allows: labels, level."; d.Message != want {
		t.Fatalf("message = %q, want %q", d.Message, want)
	}
	one(t, diagnoseCH(QueryCheck{GroupBy: "body.user"}), FieldGroupBy, CodeGroupColumnNotAllowed)
	for _, allowed := range []string{"level", "labels.app"} {
		if got := diagnoseCH(QueryCheck{GroupBy: allowed}); len(got) != 0 {
			t.Fatalf("%s: the severity column and a column with group_by are allowed, got %+v", allowed, got)
		}
	}
}

func TestDiagnose_RawQuery(t *testing.T) {
	d := one(t, diagnoseCH(QueryCheck{RawQuery: "1 = 1"}), FieldRawQuery, CodeRawQueryNotChecked)
	if d.Severity != SeverityWarning || HasErrors([]Diagnostic{d}) {
		t.Fatalf("an unchecked raw query is a warning, got %+v", d)
	}

	src := SourceContext{Kind: "clickhouse", Columns: checkSchema, SupportRawQuery: true}
	one(t, Diagnose(nil, src, QueryCheck{RawQuery: "1 = 1"}), FieldRawQuery, CodeRawQueryNotPermitted)
	src.SupportRawQuery = false
	one(t, Diagnose(nil, src, QueryCheck{RawQuery: "1 = 1"}), FieldRawQuery, CodeRawQueryNotSupported)
}

type fakeChecker struct {
	DataSource
	fe    FieldErrors
	calls int
}

func (f *fakeChecker) CheckRead(SourceContext, ReadInput) (FieldErrors, error) {
	f.calls++
	return f.fe, nil
}

func TestDiagnose_BuildRunsOnlyOnACleanQuery(t *testing.T) {
	src := SourceContext{Kind: "clickhouse", Columns: checkSchema}
	ds := &fakeChecker{fe: FieldErrors{"query": "cannot build"}}

	one(t, Diagnose(ds, src, QueryCheck{Query: "message = 'x'"}), FieldQuery, CodeBuildFailed)
	if ds.calls != 1 {
		t.Fatalf("calls = %d", ds.calls)
	}
	one(t, Diagnose(ds, src, QueryCheck{Query: "nope = 1"}), FieldQuery, "unknown_column")
	if ds.calls != 1 {
		t.Fatalf("the build ran on a query with errors")
	}
}

func TestFlyQLSchema_ValuesAsAList(t *testing.T) {
	cols := json.RawMessage(`{"level": {"type": "string", "values": ["info", "error"]}}`)
	src := SourceContext{Kind: "docker", Columns: cols}
	one(t, Diagnose(nil, src, QueryCheck{Query: "level = 'debug'"}), FieldQuery, "value_not_allowed")
	if diags := Diagnose(nil, src, QueryCheck{Query: "level = 'info'"}); len(diags) != 0 {
		t.Fatalf("diagnostics = %+v", diags)
	}
}

func TestDiagnose_UnreadableColumns(t *testing.T) {
	src := SourceContext{Kind: "clickhouse", Columns: json.RawMessage(`[1]`)}
	one(t, Diagnose(nil, src, QueryCheck{Query: "a = 1"}), FieldQuery, CodeSourceColumnsUnusable)
}

func TestDiagnose_ARegularExpressionThatDoesNotCompile(t *testing.T) {
	d := one(t, diagnoseCH(QueryCheck{Query: "message ~ '([unclosed'"}), FieldQuery, CodeInvalidRegexp)
	wantRange(t, d, 10, 22)
	if d.Message != "The regular expression is not valid: missing closing ]: `[unclosed`" {
		t.Fatalf("message = %q", d.Message)
	}
	one(t, diagnoseCH(QueryCheck{Query: "level = 'info' and (message !~ 'a(' or message = 'x')"}), FieldQuery, CodeInvalidRegexp)
	for _, good := range []string{"message ~ '(?i)^err.*[0-9]+$'", "message !~ 'a|b'", "message = '([unclosed'"} {
		if got := diagnoseCH(QueryCheck{Query: good}); len(got) != 0 {
			t.Fatalf("%s: got %+v", good, got)
		}
	}
}
