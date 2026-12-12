package common_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/common"
)

func TestNormalizeBasePath_Accepts(t *testing.T) {
	cases := map[string]string{
		"":                    "",
		"/":                   "",
		"///":                 "",
		"/telescope":          "/telescope",
		"/telescope/":         "/telescope",
		"  /telescope/  ":     "/telescope",
		"/a/b/c":              "/a/b/c",
		"/observability/logs": "/observability/logs",
	}
	for in, want := range cases {
		got, err := common.NormalizeBasePath(in)
		require.NoError(t, err, "input %q", in)
		assert.Equal(t, want, got, "input %q", in)
	}
}

func TestNormalizeBasePath_Rejects(t *testing.T) {
	for _, in := range []string{
		"telescope",
		"//evil.example.com",
		"/a/../b",
		"https://example.com/telescope",
		"/telescope?x=1",
		"/telescope#frag",
		"/tele%2Fscope",
	} {
		_, err := common.NormalizeBasePath(in)
		assert.Error(t, err, "input %q must be rejected", in)
	}
}

func TestJoinBasePath(t *testing.T) {
	assert.Equal(t, "/login", common.JoinBasePath("", "/login"))
	assert.Equal(t, "/", common.JoinBasePath("", "/"))
	assert.Equal(t, "/telescope/login", common.JoinBasePath("/telescope", "/login"))
	assert.Equal(t, "/telescope/", common.JoinBasePath("/telescope", "/"))
	assert.Equal(t, "/telescope/", common.JoinBasePath("/telescope", ""))
	assert.Equal(t, "/telescope/static/x.js", common.JoinBasePath("/telescope", "/static/x.js"))
}

func TestBaseHref(t *testing.T) {
	assert.Equal(t, "/", common.BaseHref(""))
	assert.Equal(t, "/telescope/", common.BaseHref("/telescope"),
		"a <base href> without a trailing slash resolves against the prefix's parent")
}
