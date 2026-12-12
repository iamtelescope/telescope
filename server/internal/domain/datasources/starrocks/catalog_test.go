package starrocks

import (
	"encoding/json"
	"strings"
	"testing"
)

// A StarRocks source always names a catalog -- the wizard defaults it to
// default_catalog -- and data and graph queries qualify their target with it.
// Autocomplete did not, so its suggestions came from whichever catalog the
// session happened to be in: with an external catalog that is either an error
// or, worse, a same-named table in the default catalog describing values the
// source never returns.
func TestAutocompleteQuery_UsesTheSourceCatalog(t *testing.T) {
	sourceData := json.RawMessage(`{"catalog":"hive_prod","database":"logs","table":"events"}`)
	catalog, database, table := extractCatalogDatabaseTable(sourceData)

	got := buildAutocompleteQuery("service", fromDBTable(catalog, database, table), "true", "")

	if !strings.Contains(got, "`hive_prod`.`logs`.`events`") {
		t.Fatalf("autocomplete must query the catalog-qualified target, got: %s", got)
	}
}

// Data, graph and autocomplete have to name the same table, or the column
// values on offer describe a different dataset than the rows.
func TestAutocompleteQuery_TargetMatchesTheFetchTarget(t *testing.T) {
	for _, sourceData := range []string{
		`{"catalog":"hive_prod","database":"logs","table":"events"}`,
		`{"catalog":"default_catalog","database":"logs","table":"events"}`,
		`{"database":"logs","table":"events"}`,
	} {
		catalog, database, table := extractCatalogDatabaseTable(json.RawMessage(sourceData))
		want := fromDBTable(catalog, database, table)

		got := buildAutocompleteQuery("service", want, "true", "")
		if !strings.Contains(got, want) {
			t.Fatalf("for %s: autocomplete target %q missing from query %s", sourceData, want, got)
		}
	}
}

// The wizard has sent `catalog` in the schema request all along; the server
// had no field for it, so it was dropped and the column lookup answered from
// the default catalog.
func TestSchemaInput_AcceptsCatalog(t *testing.T) {
	var in schemaInput
	if err := json.Unmarshal([]byte(`{"catalog":"hive_prod","database":"logs","table":"events"}`), &in); err != nil {
		t.Fatal(err)
	}
	if in.Catalog != "hive_prod" {
		t.Fatalf("schema requests must carry the catalog, got %q", in.Catalog)
	}
}
