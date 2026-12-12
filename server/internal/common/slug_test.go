package common

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateSlug(t *testing.T) {
	valid := []string{
		"a",
		"new",
		"nginx",
		"clickhouse-prod",
		"a1",
		"a-1",
		"x" + strings.Repeat("y", 62),
	}
	for _, s := range valid {
		assert.NoError(t, ValidateSlug(s), s)
	}

	invalid := []string{
		"Nginx",
		"my_source",
		"1abc",
		"123",
		"abc-",
		"-abc",
		"-",
		"a b",
		"a.b",
		"ж",
		"x" + strings.Repeat("y", 63),
	}
	for _, s := range invalid {
		assert.ErrorIs(t, ValidateSlug(s), ErrSlugFormat, s)
	}

	assert.ErrorIs(t, ValidateSlug(""), ErrSlugRequired)
}

func TestSlugFromName(t *testing.T) {
	cases := map[string]string{
		"Nginx":                        "nginx",
		"ClickHouse Prod":              "clickhouse-prod",
		"  my_source  ":                "my-source",
		"a -- b":                       "a-b",
		"2024 report":                  "report",
		"123":                          "",
		"Логи":                         "",
		"Логи nginx":                   "nginx",
		"café au lait":                 "caf-au-lait",
		"trailing!!!":                  "trailing",
		"web-01":                       "web-01",
		strings.Repeat("a", 70):        strings.Repeat("a", 63),
		strings.Repeat("a", 62) + " b": strings.Repeat("a", 62),
	}
	for in, want := range cases {
		got := SlugFromName(in)
		assert.Equal(t, want, got, in)
		if got != "" {
			assert.True(t, IsSlug(got), "%q -> %q", in, got)
		}
	}
}

func TestSlugWithSuffix(t *testing.T) {
	assert.Equal(t, "web-2", SlugWithSuffix("web", "2"))
	long := strings.Repeat("a", 62) + "b"
	got := SlugWithSuffix(long, "12")
	assert.Len(t, got, SlugMaxLen)
	assert.True(t, IsSlug(got))
	assert.True(t, strings.HasSuffix(got, "-12"))

	dashy := strings.Repeat("a", 60) + "-bcd"
	got = SlugWithSuffix(dashy, "2")
	assert.Equal(t, strings.Repeat("a", 60)+"-2", got)
}

func takenSet(slugs ...string) func(context.Context, string) (bool, error) {
	set := map[string]bool{}
	for _, s := range slugs {
		set[s] = true
	}
	return func(_ context.Context, s string) (bool, error) { return set[s], nil }
}

func TestGenerateSlug(t *testing.T) {
	ctx := context.Background()

	got, err := GenerateSlug(ctx, "Nginx Logs", "src", takenSet())
	require.NoError(t, err)
	assert.Equal(t, "nginx-logs", got)

	got, err = GenerateSlug(ctx, "Nginx Logs", "src", takenSet("nginx-logs"))
	require.NoError(t, err)
	assert.Equal(t, "nginx-logs-2", got)

	got, err = GenerateSlug(ctx, "Nginx Logs", "src", takenSet("nginx-logs", "nginx-logs-2"))
	require.NoError(t, err)
	assert.Equal(t, "nginx-logs-3", got)

	got, err = GenerateSlug(ctx, "Логи", "grp", takenSet())
	require.NoError(t, err)
	assert.Regexp(t, `^grp-[a-z0-9]{5}$`, got)
	assert.True(t, IsSlug(got))

	got, err = GenerateSlug(ctx, "", "tok", takenSet())
	require.NoError(t, err)
	assert.Regexp(t, `^tok-[a-z0-9]{5}$`, got)
}

func TestGenerateSlug_ExhaustedNumbersFallsBackToRandomTail(t *testing.T) {
	used := []string{"web"}
	for i := 2; i <= slugNumberedAttempts; i++ {
		used = append(used, SlugWithSuffix("web", strconv.Itoa(i)))
	}
	got, err := GenerateSlug(context.Background(), "web", "src", takenSet(used...))
	require.NoError(t, err)
	assert.Regexp(t, `^web-[a-z0-9]{5}$`, got)
}

func TestGenerateSlug_PropagatesLookupError(t *testing.T) {
	boom := errors.New("boom")
	_, err := GenerateSlug(context.Background(), "web", "src", func(context.Context, string) (bool, error) {
		return false, boom
	})
	assert.ErrorIs(t, err, boom)
}

func TestRandomSlugTail(t *testing.T) {
	tail := RandomSlugTail(8)
	assert.Regexp(t, `^[a-z0-9]{8}$`, tail)
}
