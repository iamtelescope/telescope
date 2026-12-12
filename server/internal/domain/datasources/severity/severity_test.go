package severity

import (
	"encoding/json"
	"testing"
)

const structuredLine = `{"time":"2026-08-17T21:16:54.331320822Z","level":"INFO","msg":"http request",` +
	`"status":200,"method":"GET","path":"/liveness","response_time_ms":0.03944,"env":"staging"}`

func compileRules(t *testing.T, raw string) *Extractor {
	t.Helper()
	return Compile(json.RawMessage(raw))
}

func TestApply_JSONPath(t *testing.T) {
	cases := []struct {
		name  string
		rules string
		line  string
		want  string
	}{
		{
			name:  "top level key",
			rules: `{"extract":[{"type":"json","path":["level"]}],"remap":[]}`,
			line:  structuredLine,
			want:  "INFO",
		},
		{
			name:  "nested key",
			rules: `{"extract":[{"type":"json","path":["log","level"]}],"remap":[]}`,
			line:  `{"log":{"level":"warn"},"timestamp":"2024-01-01"}`,
			want:  "warn",
		},
		{
			name:  "missing key falls through to UNKNOWN",
			rules: `{"extract":[{"type":"json","path":["severity"]}],"remap":[]}`,
			line:  structuredLine,
			want:  Unknown,
		},
		{
			name:  "path naming the body column does not resolve",
			rules: `{"extract":[{"type":"json","path":["body","level"]}],"remap":[]}`,
			line:  structuredLine,
			want:  Unknown,
		},
		{
			name:  "plain text line",
			rules: `{"extract":[{"type":"json","path":["level"]}],"remap":[]}`,
			line:  "starting up",
			want:  Unknown,
		},
		{
			name:  "numeric level",
			rules: `{"extract":[{"type":"json","path":["level"]}],"remap":[]}`,
			line:  `{"level":30}`,
			want:  "30",
		},
		{
			name:  "object value is not a level",
			rules: `{"extract":[{"type":"json","path":["level"]}],"remap":[]}`,
			line:  `{"level":{"number":30}}`,
			want:  Unknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compileRules(t, tc.rules).Apply(tc.line); got != tc.want {
				t.Fatalf("Apply() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApply_Regex(t *testing.T) {
	cases := []struct {
		name  string
		rules string
		line  string
		want  string
	}{
		{
			name:  "capture group",
			rules: `{"extract":[{"type":"regex","pattern":"\\[(\\w+)\\]","group":1}],"remap":[]}`,
			line:  "[ERROR] Connection failed",
			want:  "ERROR",
		},
		{
			name:  "group zero is the whole match",
			rules: `{"extract":[{"type":"regex","pattern":"\\[(\\w+)\\]","group":0}],"remap":[]}`,
			line:  "[ERROR] Connection failed",
			want:  "[ERROR]",
		},
		{
			name:  "case insensitive",
			rules: `{"extract":[{"type":"regex","pattern":"(error)","group":1,"case_insensitive":true}],"remap":[]}`,
			line:  "an Error happened",
			want:  "Error",
		},
		{
			name:  "no match",
			rules: `{"extract":[{"type":"regex","pattern":"\\[(\\w+)\\]","group":1}],"remap":[]}`,
			line:  "nothing bracketed here",
			want:  Unknown,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := compileRules(t, tc.rules).Apply(tc.line); got != tc.want {
				t.Fatalf("Apply() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestApply_FirstExtractWins(t *testing.T) {
	rules := `{"extract":[
		{"type":"json","path":["level"]},
		{"type":"regex","pattern":"\\[(\\w+)\\]","group":1}
	],"remap":[]}`

	e := compileRules(t, rules)

	if got := e.Apply(structuredLine); got != "INFO" {
		t.Fatalf("json line: Apply() = %q, want INFO", got)
	}
	if got := e.Apply("[DEBUG] plain text"); got != "DEBUG" {
		t.Fatalf("plain line: Apply() = %q, want DEBUG", got)
	}
}

func TestApply_Remap(t *testing.T) {
	rules := `{"extract":[{"type":"json","path":["level"]}],"remap":[
		{"pattern":"warn.*","value":"WARN","case_insensitive":true},
		{"pattern":"err|error","value":"ERROR","case_insensitive":true}
	]}`
	e := compileRules(t, rules)

	cases := map[string]string{
		`{"level":"warning"}`: "WARN",
		`{"level":"WARN"}`:    "WARN",
		`{"level":"err"}`:     "ERROR",
		`{"level":"notice"}`:  "notice",
	}
	for line, want := range cases {
		if got := e.Apply(line); got != want {
			t.Fatalf("Apply(%s) = %q, want %q", line, got, want)
		}
	}
}

func TestApply_RemapIsFullMatch(t *testing.T) {
	rules := `{"extract":[{"type":"json","path":["level"]}],"remap":[
		{"pattern":"warn","value":"WARN","case_insensitive":false}
	]}`
	e := compileRules(t, rules)

	if got := e.Apply(`{"level":"warning"}`); got != "warning" {
		t.Fatalf("Apply() = %q, want the value unchanged", got)
	}
	if got := e.Apply(`{"level":"warn"}`); got != "WARN" {
		t.Fatalf("Apply() = %q, want WARN", got)
	}
}

func TestCompile_NoRules(t *testing.T) {
	for _, raw := range []string{"", "null", `{"extract":[],"remap":[]}`, "not json"} {
		if e := Compile(json.RawMessage(raw)); e != nil {
			t.Fatalf("Compile(%q) = %v, want nil", raw, e)
		}
	}
	var e *Extractor
	if got := e.Apply(structuredLine); got != Unknown {
		t.Fatalf("nil Apply() = %q, want UNKNOWN", got)
	}
}

func TestCompile_SkipsInvalidRules(t *testing.T) {
	rules := `{"extract":[
		{"type":"regex","pattern":"([a-z","group":1},
		{"type":"json","path":["level"]}
	],"remap":[{"pattern":"(unclosed","value":"X"}]}`

	if got := compileRules(t, rules).Apply(structuredLine); got != "INFO" {
		t.Fatalf("Apply() = %q, want INFO", got)
	}
}
