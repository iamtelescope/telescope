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
