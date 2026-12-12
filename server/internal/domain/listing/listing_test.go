package listing

import (
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPageNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   Page
		want Page
	}{
		{"zero limit gets the default", Page{}, Page{Limit: DefaultLimit}},
		{"limit within bounds is kept", Page{Limit: 10, Offset: 30}, Page{Limit: 10, Offset: 30}},
		{"limit above max is clamped", Page{Limit: MaxLimit + 1}, Page{Limit: MaxLimit}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.in.Normalize()
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPageNormalize_RejectsNegatives(t *testing.T) {
	for _, in := range []Page{{Limit: -1}, {Offset: -1}} {
		_, err := in.Normalize()
		var inv *InvalidError
		require.True(t, errors.As(err, &inv), "%+v", in)
	}
}

func TestNormalizeSearch(t *testing.T) {
	got, err := NormalizeSearch("  prod  ")
	require.NoError(t, err)
	assert.Equal(t, "prod", got)

	got, err = NormalizeSearch(strings.Repeat("日", MaxSearchLength))
	require.NoError(t, err, "the limit counts characters, not bytes")
	assert.Equal(t, MaxSearchLength, len([]rune(got)))

	_, err = NormalizeSearch(strings.Repeat("x", MaxSearchLength+1))
	var inv *InvalidError
	require.True(t, errors.As(err, &inv))
	assert.Equal(t, "q", inv.Field)
}

func TestSortKey(t *testing.T) {
	type key string
	allowed := []key{"name", "slug"}

	got, err := SortKey(Sort{}, allowed, "name")
	require.NoError(t, err)
	assert.Equal(t, key("name"), got)

	got, err = SortKey(Sort{Key: "slug"}, allowed, "name")
	require.NoError(t, err)
	assert.Equal(t, key("slug"), got)

	_, err = SortKey(Sort{Key: "name; DROP TABLE sources"}, allowed, "name")
	var inv *InvalidError
	require.True(t, errors.As(err, &inv))
	assert.Equal(t, "sort", inv.Field)
}
