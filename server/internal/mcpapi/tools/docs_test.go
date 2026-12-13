package tools_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/mcpapi/tools"
)

const (
	toolsDoc   = "../../../../docs/src/content/docs/concepts/mcp-tools.md"
	toolsStart = "<!-- generated: mcp tools -->"
	toolsEnd   = "<!-- end of generated mcp tools -->"
)

func toolKind(readOnly, destructive bool) string {
	switch {
	case readOnly:
		return "reads"
	case destructive:
		return "deletes"
	}
	return "changes"
}

func renderTools(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString(toolsStart + "\n\n")
	all := tools.All(tools.Deps{})
	total := 0
	for _, tool := range all {
		spec := tool.Spec()
		raw, err := tool.InputSchema()
		require.NoError(t, err, spec.Name)
		size := len(spec.Name) + len(spec.Title) + len(spec.Description) + len(raw)
		total += size
		fmt.Fprintf(&b, "- `%s` (%s): %s. Needs %s. Context: %d bytes, ~%d tokens.\n",
			spec.Name, toolKind(spec.ReadOnly, spec.Destructive), spec.Title, spec.Needs, size, size/4)
	}
	fmt.Fprintf(&b, "\nAll %d tools together: %d bytes, ~%d tokens.\n", len(all), total, total/4)
	b.WriteString("\n" + toolsEnd)
	return b.String()
}

func TestToolsDocs_ListEveryTool(t *testing.T) {
	raw, err := os.ReadFile(toolsDoc)
	require.NoError(t, err)
	doc := string(raw)
	start, end := strings.Index(doc, toolsStart), strings.Index(doc, toolsEnd)
	require.True(t, start >= 0 && end > start, "the page has no generated section")
	want := renderTools(t)
	if doc[start:end+len(toolsEnd)] == want {
		return
	}
	if os.Getenv("TELESCOPE_UPDATE_DOCS") != "" {
		require.NoError(t, os.WriteFile(toolsDoc, []byte(doc[:start]+want+doc[end+len(toolsEnd):]), 0o644))
		return
	}
	t.Errorf("%s is out of date with the tools; run the test with TELESCOPE_UPDATE_DOCS=1", toolsDoc)
}
