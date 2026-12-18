package clickhouse

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFormatWith_APanicLeavesTheQueryAsItIs(t *testing.T) {
	boom := func(string) (string, error) { panic("a bug in the library") }
	assert.Equal(t, "SELECT 1", formatWith(boom, "SELECT 1"))
}

func TestFormatSQL_NestingDoesNotBlowUpTheAnswer(t *testing.T) {
	nested := func(n int) string {
		return "SELECT a FROM t WHERE " + strings.Repeat("(SELECT ", n) + "1" + strings.Repeat(")", n)
	}
	long := nested(60_000)
	assert.True(t, formatSQL(long) == long, "a query over the limit stays as it is")
	assert.Less(t, len(formatSQL(nested(3_600))), 16<<20)
}
