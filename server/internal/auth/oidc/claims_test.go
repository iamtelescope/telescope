package oidc

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUnmetRequiredClaim(t *testing.T) {
	raw := map[string]any{
		"hd":             "example.com",
		"groups":         []any{"dev", "telescope-users", 7.0},
		"email_verified": true,
		"level":          3.0,
		"nested":         map[string]any{"a": "b"},
	}
	cases := []struct {
		name     string
		required map[string][]string
		unmet    string
	}{
		{"nothing is required", nil, ""},
		{"a text claim with its value", map[string][]string{"hd": {"example.com"}}, ""},
		{"one of the allowed values", map[string][]string{"hd": {"other.com", "example.com"}}, ""},
		{"a text claim with another value", map[string][]string{"hd": {"other.com"}}, "hd"},
		{"a list that holds an allowed value", map[string][]string{"groups": {"telescope-users"}}, ""},
		{"a list that holds none", map[string][]string{"groups": {"admins"}}, "groups"},
		{"a boolean is compared as text", map[string][]string{"email_verified": {"true"}}, ""},
		{"a number is compared as text", map[string][]string{"level": {"3"}}, ""},
		{"a claim that is not in the token", map[string][]string{"tid": {"t1"}}, "tid"},
		{"an object is never a match", map[string][]string{"nested": {"b"}}, "nested"},
		{"every claim must be met", map[string][]string{"hd": {"example.com"}, "groups": {"admins"}}, "groups"},
		{"the value is not a prefix match", map[string][]string{"hd": {"example"}}, "hd"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claim, unmet := unmetRequiredClaim(raw, tc.required)
			assert.Equal(t, tc.unmet, claim)
			assert.Equal(t, tc.unmet != "", unmet)
		})
	}
}

func TestProviderGroups(t *testing.T) {
	mapping := map[string]string{"idp-admins": "admins", "idp-ops": "operators", "idp-sre": "operators"}

	empty := providerGroups(map[string]any{"groups": []any{"idp-admins"}}, "", nil)
	require.NotNil(t, empty, "no mapping still syncs: the groups this provider granted before are taken away")
	assert.Empty(t, empty.Managed)
	assert.Empty(t, empty.Granted)

	got := providerGroups(map[string]any{"groups": []any{"idp-sre", "idp-ops", "someone-else", "admins"}}, "groups", mapping)
	require.NotNil(t, got)
	assert.Equal(t, []string{"admins", "operators"}, got.Managed, "every group of the mapping is managed")
	assert.Equal(t, []string{"operators"}, got.Granted,
		"only a name of the mapping gives a group: a claim value that is the slug of a group gives nothing")

	one := providerGroups(map[string]any{"groups": "idp-admins"}, "groups", mapping)
	assert.Equal(t, []string{"admins"}, one.Granted, "one group as text")

	for name, raw := range map[string]map[string]any{
		"no claim":            {},
		"a claim of a number": {"groups": 5.0},
		"an object":           {"groups": map[string]any{"idp-admins": true}},
		"an empty list":       {"groups": []any{}},
	} {
		none := providerGroups(raw, "groups", mapping)
		require.NotNil(t, none, name)
		assert.Empty(t, none.Granted, name)
		assert.Equal(t, []string{"admins", "operators"}, none.Managed, "%s: the groups are still managed, so the user leaves them", name)
	}
}
