package sources

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/iamtelescope/telescope/internal/domain/datasources"
)

func linked(column string) ScopeField {
	return ScopeField{Column: column, Values: ScopeValuesSource, Source: "lookup", SourceColumn: column}
}

func TestValidateScope(t *testing.T) {
	columns := map[string]Column{"region": {}, "ns": {}, "ts": {}}
	check := func(sourceType string, scope ...ScopeField) string {
		_, msg := validateScope("clickhouse", sourceType, Input{TimeColumn: "ts", Scope: scope}, columns)
		return msg
	}
	assert.Empty(t, check(TypeLogs, linked("region"), linked("ns")))
	assert.Empty(t, check(TypeGeneric))

	assert.Contains(t, check(TypeGeneric, linked("region")), "of the type logs")
	assert.Contains(t, check(TypeLogs, linked("region"), linked("region")), "more than once")

	child := linked("ns")
	child.DependsOn = "region"
	assert.Empty(t, check(TypeLogs, linked("region"), child))
	assert.Contains(t, check(TypeLogs, child, linked("region")), "a field above it")
	assert.Contains(t, check(TypeLogs, ScopeField{Column: "region", Values: ScopeValuesAny}, child), "from the same source")
	assert.Contains(t, check(TypeLogs, linked("gone")), "was not found")
	for letterCase, ok := range map[string]bool{"": true, "lower": true, "upper": true, "title": false} {
		f := linked("region")
		f.SourceCase = letterCase
		assert.Equal(t, ok, check(TypeLogs, f) == "", letterCase)
	}
	assert.Contains(t, check(TypeLogs, linked("ts")), "time range")
	assert.Contains(t, check(TypeLogs, ScopeField{Column: "region", Values: ScopeValuesList, List: []string{" "}}), "the list needs")
	assert.Contains(t, check(TypeLogs, ScopeField{Column: "region", Values: "sql"}), "values must be")

	for kind, ok := range map[string]bool{"starrocks": true, "docker": false, "kubernetes": false} {
		_, msg := validateScope(kind, TypeLogs, Input{Scope: []ScopeField{linked("region")}}, columns)
		assert.Equal(t, ok, msg == "", kind)
		assert.Equal(t, ok, validateType(kind, TypeGeneric) == "", kind)
	}
}

func TestValidateCreate_GenericHasNoSeverity(t *testing.T) {
	check := func(sourceType string, severity *string) FieldErrors {
		_, errs := ValidateCreate("clickhouse", Input{
			Kind: "clickhouse", Type: sourceType, Slug: "lookup", Name: "Lookup", TimeColumn: "ts",
			SeverityColumn:       severity,
			Columns:              []Column{{Name: "ts", Type: "DateTime"}, {Name: "level", Type: "String"}},
			DefaultChosenColumns: []string{"level"},
			Connection:           "ch",
			Data:                 &ClickhouseData{Database: "d", Table: "t"},
		})
		return errs
	}
	level, empty := "level", ""
	assert.Empty(t, check(TypeLogs, &level))
	assert.Empty(t, check(TypeGeneric, nil))
	assert.Empty(t, check(TypeGeneric, &empty))
	assert.Equal(t, FieldErrors{"severity_column": "A source of the type generic has no severity"}, check(TypeGeneric, &level))
}

func TestBindScope(t *testing.T) {
	scope := []ScopeField{
		{Column: "region", Required: true, Values: ScopeValuesAny},
		{Column: "env", Values: ScopeValuesList, List: []string{"prod", "dev"}},
	}
	bind := func(given map[string]any) (fetchTarget, string) {
		target := fetchTarget{scope: scope}
		return target, bindScope(&target, given, nil)["context_columns"]
	}
	for _, missing := range []map[string]any{nil, {"region": ""}, {"region": []any{" "}}, {"env": "prod"}} {
		_, msg := bind(missing)
		assert.Contains(t, msg, "requires a value for: region")
	}
	_, msg := bind(map[string]any{"region": "eu", "env": "qa"})
	assert.Contains(t, msg, `"qa" is not in the list`)
	scope[1].AllowOther = true
	_, msg = bind(map[string]any{"region": "eu", "env": "qa"})
	assert.Empty(t, msg, "a list that allows other values takes them")
	scope[1].AllowOther = false
	_, msg = bind(map[string]any{"region": "eu", "zone": "a"})
	assert.Contains(t, msg, "Unknown scope field: zone")
	_, msg = bind(map[string]any{"region": 1.0})
	assert.NotEmpty(t, msg)

	target := fetchTarget{scope: scope}
	assert.Nil(t, bindScope(&target, map[string]any{"region": []any{"eu", "us", "eu"}, "env": "dev, prod"}, nil))
	assert.Equal(t, []datasources.ScopeFilter{
		{Column: "region", Values: []string{"eu", "us"}},
		{Column: "env", Values: []string{"dev", "prod"}},
	}, target.src.Scope)
}

func TestScopeValues_ACommaInsideAValue(t *testing.T) {
	for given, want := range map[string][]string{
		`a, b,`:        {"a", "b"},
		`eu\, west,us`: {"eu, west", "us"},
		`a\\,b`:        {`a\`, "b"},
		`a\\\,b`:       {`a\,b`},
		`C:\dir,tail\`: {`C:\dir`, `tail\`},
		`\,`:           {","},
	} {
		got, msg := scopeValues(given)
		assert.Empty(t, msg)
		assert.Equal(t, want, got, given)
	}
	got, _ := scopeValues([]any{`a,b`, `c\,d`})
	assert.Equal(t, []string{`a,b`, `c\,d`}, got, "a list needs no escaping")
}

func TestDescribeBrokenViews(t *testing.T) {
	added := []datasources.ScopeFilter{{Column: "region"}, {Column: "ns"}}
	assert.Empty(t, describeBrokenViews([]string{"body = 'region'", "region = "}, added))
	assert.Contains(t, describeBrokenViews([]string{"ns = 'a' and region = 'b'", "body = 'c'"}, added)[0],
		"1 saved view of this source uses ns, region in its query")
	assert.Contains(t, describeBrokenViews([]string{"ns = 'a'", "ns = 'b'"}, added)[0],
		"2 saved views of this source use ns in their queries")
}

func TestParentFilters_FollowsTheChain(t *testing.T) {
	region, cell, ns := linked("region"), linked("cell"), linked("ns")
	region.SourceColumn, cell.DependsOn, ns.DependsOn = "Region", "region", "cell"
	region.SourceCase = datasources.CaseLower
	got, msg := parentFilters([]ScopeField{region, cell, ns}, ns, map[string]any{"region": "eu,us", "ns": "ignored"})
	assert.Empty(t, msg)
	assert.Equal(t, []datasources.ScopeFilter{{Column: "Region", Case: datasources.CaseLower, Values: []string{"eu", "us"}}}, got,
		"a parent without a value does not narrow, its own parent still does")
}
