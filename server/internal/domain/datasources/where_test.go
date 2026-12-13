package datasources

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWhere_KeepsTheWindowAroundAnOr(t *testing.T) {
	window := "ts >= 1 AND ts < 2"
	assert.Equal(t, "ts >= 1 AND ts < 2 AND (a = 1 OR b = 2) AND (service = 'api' OR service = 'worker')",
		Where(window, "a = 1 OR b = 2", "service = 'api' OR service = 'worker'"))
	assert.Equal(t, window, Where(window, "true", ""), "no filter, no raw: the window alone")
	assert.Equal(t, window+" AND (x)", Where(window, "", "x"))
}

func TestWhere_EverySQLBuilderUsesIt(t *testing.T) {
	glued := regexp.MustCompile(`WHERE %s AND %s`)
	for _, dir := range []string{"clickhouse", "starrocks"} {
		files, err := filepath.Glob(filepath.Join(dir, "fetch_*.go"))
		require.NoError(t, err)
		require.NotEmpty(t, files)
		for _, f := range files {
			src, err := os.ReadFile(f)
			require.NoError(t, err)
			assert.False(t, glued.Match(src), "%s glues WHERE clauses itself; use datasources.Where", f)
		}
	}
}
