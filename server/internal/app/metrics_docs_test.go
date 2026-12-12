package app

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/observability"
)

const (
	monitoringDoc = "../../../docs/src/content/docs/setup/monitoring.md"
	metricsStart  = "<!-- generated: metrics -->"
	metricsEnd    = "<!-- end of generated metrics -->"
)

func renderMetrics() string {
	var b strings.Builder
	b.WriteString(metricsStart + "\n\n")
	for _, m := range observability.Documented() {
		b.WriteString("- `" + m.Name + "` (" + m.Type)
		if len(m.Labels) > 0 {
			b.WriteString("; labels `" + strings.Join(m.Labels, "`, `") + "`")
		}
		b.WriteString("): " + m.Help + "\n")
	}
	b.WriteString("\n" + metricsEnd)
	return b.String()
}

func TestMetricsDocs_ListEveryMetric(t *testing.T) {
	raw, err := os.ReadFile(monitoringDoc)
	require.NoError(t, err)
	doc := string(raw)
	start, end := strings.Index(doc, metricsStart), strings.Index(doc, metricsEnd)
	require.True(t, start >= 0 && end > start, "the page has no generated section")
	want := renderMetrics()
	if doc[start:end+len(metricsEnd)] == want {
		return
	}
	if os.Getenv("TELESCOPE_UPDATE_DOCS") != "" {
		require.NoError(t, os.WriteFile(monitoringDoc, []byte(doc[:start]+want+doc[end+len(metricsEnd):]), 0o644))
		return
	}
	t.Errorf("%s is out of date with the metric definitions; run the test with TELESCOPE_UPDATE_DOCS=1", monitoringDoc)
}
