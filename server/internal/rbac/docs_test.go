package rbac

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const rolesDoc = "../../../docs/src/content/docs/concepts/roles.md"

var kindHeadings = map[string]string{
	RoleKindGlobal:         "Global",
	RoleKindSource:         "On a source",
	RoleKindConnection:     "On a connection",
	RoleKindServiceAccount: "On a service account",
}

func code(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "`" + n + "`"
	}
	return strings.Join(out, ", ")
}

func renderBuiltinRoles() string {
	var b strings.Builder
	for _, kind := range RoleKinds() {
		b.WriteString("\n### " + kindHeadings[kind] + "\n\n")
		for _, r := range RolesForKind(kind) {
			b.WriteString("- **" + r.Name + "** (`" + r.Slug + "`): " + r.Description + ". Gives " + code(r.Permissions) + ".\n")
		}
	}
	return b.String()
}

func renderPermissions() string {
	var b strings.Builder
	for _, kind := range RoleKinds() {
		b.WriteString("\n### " + kindHeadings[kind] + "\n\n")
		for _, p := range Catalog[kind] {
			b.WriteString("- `" + p.Name + "`: " + p.Description + ".\n")
			for _, op := range p.Operations {
				b.WriteString("  - " + op + "\n")
			}
		}
	}
	return b.String()
}

func renderOperations() string {
	var b strings.Builder
	for _, kind := range RoleKinds() {
		b.WriteString("\n### " + kindHeadings[kind] + "\n\n")
		type row struct{ op, perm string }
		var rows []row
		for _, p := range Catalog[kind] {
			for _, op := range p.Operations {
				rows = append(rows, row{op, p.Name})
			}
		}
		slices.SortStableFunc(rows, func(a, b row) int { return strings.Compare(strings.ToLower(a.op), strings.ToLower(b.op)) })
		for _, r := range rows {
			b.WriteString("- " + r.op + ": `" + r.perm + "`\n")
		}
	}
	return b.String()
}

func TestRoleDocs_AreGeneratedFromTheCatalogue(t *testing.T) {
	raw, err := os.ReadFile(rolesDoc)
	require.NoError(t, err)
	doc := string(raw)
	sections := []struct {
		name   string
		render func() string
	}{
		{"built-in roles", renderBuiltinRoles},
		{"permissions", renderPermissions},
		{"operations", renderOperations},
	}
	updated, stale := doc, []string{}
	for _, sec := range sections {
		start, end := "<!-- generated: "+sec.name+" -->", "<!-- end of generated "+sec.name+" -->"
		i, j := strings.Index(updated, start), strings.Index(updated, end)
		require.True(t, i >= 0 && j > i, "the page has no generated %s section", sec.name)
		want := start + "\n" + sec.render() + "\n" + end
		if updated[i:j+len(end)] != want {
			stale = append(stale, sec.name)
			updated = updated[:i] + want + updated[j+len(end):]
		}
	}
	if len(stale) == 0 {
		return
	}
	if os.Getenv("TELESCOPE_UPDATE_DOCS") != "" {
		require.NoError(t, os.WriteFile(rolesDoc, []byte(updated), 0o644))
		return
	}
	t.Errorf("%s is out of date in %v; run the test with TELESCOPE_UPDATE_DOCS=1", rolesDoc, stale)
}
