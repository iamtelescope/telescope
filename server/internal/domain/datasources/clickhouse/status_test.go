package clickhouse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTimeUnit(t *testing.T) {
	at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	assert.Equal(t, "", timeUnit(0))
	assert.Equal(t, "", timeUnit(-1))
	assert.Equal(t, "", timeUnit(float64(at.Unix())))
	assert.Equal(t, "milliseconds", timeUnit(float64(at.UnixMilli())))
	assert.Equal(t, "microseconds", timeUnit(float64(at.UnixMicro())))
	assert.Equal(t, "nanoseconds", timeUnit(float64(at.UnixNano())))
}

func TestTimeColumnItem_KeepsBothNotes(t *testing.T) {
	unit, key := "The values look like milliseconds", "Not in the sorting key and not in the partition key"

	both := timeColumnItem("ts", "MergeTree", "id", "", "milliseconds")
	assert.True(t, both.Warn)
	assert.Regexp(t, "^"+unit+".*"+key, both.Note)

	noKey := timeColumnItem("ts", "MergeTree", "id", "", "")
	assert.True(t, noKey.Warn)
	assert.Regexp(t, "^"+key, noKey.Note)

	wrongUnit := timeColumnItem("ts", "MergeTree", "ts", "", "milliseconds")
	assert.True(t, wrongUnit.Warn)
	assert.Regexp(t, "^"+unit+".*In the sorting key", wrongUnit.Note)

	assert.False(t, timeColumnItem("ts", "MergeTree", "ts", "", "").Warn)
}
