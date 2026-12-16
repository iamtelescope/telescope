package clickhouse

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func TestNewestWindows(t *testing.T) {
	to := time.Date(2026, 12, 16, 12, 0, 0, 999, time.UTC)
	sizes := func(length time.Duration) []time.Duration {
		from := to.Add(-length)
		got := newestWindows(datasources.TimeRange{From: from, To: to})
		end := to
		out := []time.Duration{}
		for _, w := range got {
			assert.Equal(t, end, w.To, "no gap and no overlap")
			out = append(out, w.To.Sub(w.From))
			end = w.From
		}
		assert.Equal(t, from, end, "the whole range is covered")
		return out
	}
	assert.Equal(t, []time.Duration{5 * time.Minute}, sizes(5*time.Minute))
	assert.Equal(t, []time.Duration{15 * time.Minute}, sizes(15*time.Minute))
	assert.Equal(t, []time.Duration{0}, sizes(0))
	assert.Equal(t, []time.Duration{15 * time.Minute, time.Hour, 4 * time.Hour, 16 * time.Hour, 2*time.Hour + 45*time.Minute}, sizes(24*time.Hour))
	assert.LessOrEqual(t, len(sizes(10*365*24*time.Hour)), 12)
	assert.LessOrEqual(t, len(sizes(250*365*24*time.Hour)), 15)
}
