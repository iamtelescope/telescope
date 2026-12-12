package tools

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

func TestDatabaseRefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		raw     string
		want    []string
		without []string
	}{
		"a number against a map of strings": {
			raw:     "sendQuery: [HTTP 500] response body: \"Code: 386. DB::Exception: There is no supertype for types String, UInt16 because some of them are String/FixedString/Enum and some of them are not: In scope SELECT count() FROM logs.otel_logs WHERE LogAttributes['http.status_code'] >= 500. (NO_COMMON_TYPE) (version 24.8.14.39 (official build))",
			want:    []string{"The database of the source refused the query: There is no supertype for types String, UInt16", "(NO_COMMON_TYPE).", "write its value in quotes"},
			without: []string{"sendQuery", "HTTP 500", "version", "24.8", "SELECT", "otel_logs", "Code: 386"},
		},
		"a text against a number": {
			raw:     "sendQuery: [HTTP 400] Code: 53. DB::Exception: Cannot convert string 'abc' to type UInt8. (TYPE_MISMATCH) (version 24.8.14.39 (official build))",
			want:    []string{"Cannot convert string 'abc' to type UInt8 (TYPE_MISMATCH).", "get_source shows the type"},
			without: []string{"version", "sendQuery"},
		},
		"a regular expression": {
			raw:     "sendQuery: [HTTP 400] Code: 427. DB::Exception: OptimizedRegularExpression: cannot compile re2: ([unclosed, error: missing ]: [unclosed. Look at https://github.com/google/re2/wiki/Syntax: while executing 'FUNCTION match(Body : 0, '([unclosed' : 3) -> match(Body, '([unclosed') UInt8 : 2'. (CANNOT_COMPILE_REGEXP) (version 24.8.14.39 (official build))",
			want:    []string{"cannot compile re2", "(CANNOT_COMPILE_REGEXP).", "regular expression after ~"},
			without: []string{"while executing", "FUNCTION match", "version"},
		},
		"text after the version, and no name of the error": {
			raw:     "sendQuery: [HTTP 400] response body: \"Code: 53. DB::Exception: Cannot convert string 'abc' to type UInt8.: while executing 'FUNCTION equals(SeverityNumber : 0, 'abc' : 1)'. \"",
			want:    []string{"Cannot convert string 'abc' to type UInt8 (TYPE_MISMATCH).", "get_source shows the type"},
			without: []string{"while executing", "FUNCTION"},
		},
		"the name of the error, then more text": {
			raw:     "Code: 53. DB::Exception: Cannot convert string 'abc' to type UInt8. (TYPE_MISMATCH) (version 25.3.1.1 (official build))\n\"; closing",
			want:    []string{"Cannot convert string 'abc' to type UInt8 (TYPE_MISMATCH).", "get_source shows the type"},
			without: []string{"version", "closing"},
		},
		"a code without a hint": {
			raw:  "Code: 241. DB::Exception: Memory limit exceeded. (MEMORY_LIMIT_EXCEEDED) (version 24.8.14.39 (official build))",
			want: []string{"The database of the source refused the query: Memory limit exceeded (MEMORY_LIMIT_EXCEEDED)."},
		},
	} {
		got, ok := databaseRefusal(tc.raw)
		require.True(t, ok, name)
		for _, want := range tc.want {
			assert.Contains(t, got, want, name)
		}
		for _, without := range tc.without {
			assert.NotContains(t, got, without, name)
		}
	}

	_, ok := databaseRefusal("dial tcp 10.0.0.1:8123: connect: connection refused")
	assert.False(t, ok, "an error that is not an answer of the database is left as it is")

	plain := &sourcesdomain.DataSourceError{Err: errors.New("dial tcp: connection refused")}
	assert.Same(t, error(plain), refuseQuery(plain))
	refused := refuseQuery(&sourcesdomain.DataSourceError{Err: errors.New("Code: 53. DB::Exception: Cannot convert string 'abc' to type UInt8. (TYPE_MISMATCH) (version 1)")})
	assert.Contains(t, refused.Error(), "refused the query")
}
