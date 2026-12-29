package datasources

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	flymatcher "github.com/iamtelescope/flyql/golang/v2/matcher"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAndRowFilter(t *testing.T) {
	assert.Equal(t, "(a = 1 OR b = 2) AND ts > 1", AndRowFilter("a = 1 OR b = 2", "ts > 1"))
	assert.Equal(t, "ts > 1", AndRowFilter("", "ts > 1"))
	assert.Equal(t, "ts > 1", AndRowFilter("  ", "ts > 1"))
	assert.Equal(t, "(a = 1 OR b = 2) AND ts > 1 AND (c = 3) AND (d = 4 OR e = 5)",
		Where(AndRowFilter("a = 1 OR b = 2", "ts > 1"), "c = 3", "d = 4 OR e = 5"))
}

func TestRowFilter_EveryReadOfATableHasIt(t *testing.T) {
	reads := regexp.MustCompile(`FROM %(\[\d+\])?[sd].* WHERE %`)
	for _, dir := range []string{"clickhouse", "starrocks"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		found := 0
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			require.NoError(t, err)
			if !reads.Match(src) {
				continue
			}
			found++
			assert.Regexp(t, `windowClause\(src|datasources\.AndRowFilter\(src\.RowFilter`, string(src), "%s reads the table without the row filter", f)
		}
		assert.GreaterOrEqual(t, found, 5, dir)
	}
}

func TestRowCondition(t *testing.T) {
	matches := func(rowFilter, query string, row map[string]any) bool {
		node, fe, err := RowCondition(rowFilter, query)
		require.NoError(t, err)
		require.Nil(t, fe)
		if node == nil {
			return true
		}
		ok, err := flymatcher.NewEvaluator().Evaluate(node, flymatcher.NewRecord(row))
		require.NoError(t, err)
		return ok
	}
	mine, other := map[string]any{"pod": "a", "body": "x"}, map[string]any{"pod": "b", "body": "x"}
	assert.True(t, matches("", "", other))
	assert.True(t, matches("pod = 'a'", "", mine))
	assert.False(t, matches("pod = 'a'", "", other))
	assert.False(t, matches("pod = 'a'", "body = 'x'", other), "a query that matches does not bring the row back")
	assert.False(t, matches("pod = 'a'", "pod = 'b' or body = 'x'", other), "an or stays inside the row filter")
	assert.False(t, matches("pod = 'a' or pod = 'c'", "body = 'y'", mine), "an or of the row filter does not skip the query")
	assert.False(t, matches("pod = 'a'", "not pod = 'a'", other))

	_, fe, err := RowCondition("pod = 'a'", "pod = 'b")
	require.NoError(t, err)
	assert.Contains(t, fe, "query")
	_, fe, err = RowCondition("pod = 'a", "body = 'x'")
	assert.Nil(t, fe, "the reader did not write it")
	assert.ErrorContains(t, err, "Row filter")
}

func TestRowFilterProblem(t *testing.T) {
	columns := json.RawMessage(`{"pod":{"type":"string"},"labels":{"type":"map"}}`)
	assert.Empty(t, RowFilterProblem("kubernetes", columns, "pod = 'a' and labels.app = 'x'"))
	assert.NotEmpty(t, RowFilterProblem("kubernetes", columns, "pod = 'a"))
	assert.Contains(t, RowFilterProblem("kubernetes", columns, "tenant = 'a'"), "tenant")
	assert.Contains(t, RowFilterProblem("kubernetes", columns, "pod ~ '('"), "regular expression")
}
