package datasources

import (
	"runtime"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValidKeys_CompactUniqueNames(t *testing.T) {
	got := ValidKeys([]string{"key\xff", "key�", "key\xfe", "key�#2", "plain"})
	assert.Equal(t, "plain", got["plain"])
	assert.Equal(t, "key�", got["key�"], "a valid key keeps its name")
	assert.Equal(t, "key�#2", got["key�#2"])
	assert.Equal(t, "key�#3", got["key\xfe"], "invalid keys take the next free number, in sorted order")
	assert.Equal(t, "key�#4", got["key\xff"])
}

func TestValidKeys_ManyCollisionsStayLinear(t *testing.T) {
	keys := make([]string, 512)
	for i := range keys {
		keys[i] = string([]byte{0x80 + byte(i/64), 0x80 + byte(i%64)})
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := ValidKeys(keys)
	runtime.ReadMemStats(&after)
	assert.Len(t, got, 512)
	seen := map[string]bool{}
	for _, name := range got {
		assert.False(t, seen[name], "names are unique")
		seen[name] = true
		assert.LessOrEqual(t, len(name), len("�#")+len(strconv.Itoa(512)))
	}
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(512*1024), "512 colliding keys must not cost tens of megabytes")
}
