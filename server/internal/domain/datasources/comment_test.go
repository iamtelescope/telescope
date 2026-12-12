package datasources

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestColumnComment(t *testing.T) {
	assert.Equal(t, "", ColumnComment("   "))
	assert.Equal(t, "The log line", ColumnComment("  The log line\n"))
	long := strings.Repeat("ж", MaxColumnDescription+10)
	got := ColumnComment(long)
	assert.Equal(t, MaxColumnDescription, len([]rune(got)), "cut by characters, never inside one")
	assert.Equal(t, "a", ColumnComment("a"+strings.Repeat(" ", MaxColumnDescription)+"b"), "no trailing space after the cut")
}
