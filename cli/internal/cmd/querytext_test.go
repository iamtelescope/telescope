package cmd

import (
	"slices"
	"testing"
)

func TestTheNextPageRepeatsAQueryReadFromStdin(t *testing.T) {
	cases := map[string]struct {
		argv []string
		want []string
	}{
		"short":  {[]string{"logs", "query", "app", "-q", "-"}, []string{"logs", "query", "app", "-q", `a = 1`}},
		"long":   {[]string{"logs", "query", "app", "--query", "-"}, []string{"logs", "query", "app", "--query", `a = 1`}},
		"inline": {[]string{"logs", "query", "app", "--query=-"}, []string{"logs", "query", "app", `--query=a = 1`}},
		"other":  {[]string{"logs", "query", "app", "--raw", "-", "-q", "x"}, []string{"logs", "query", "app", "--raw", "-", "-q", "x"}},
		"source": {[]string{"logs", "query", "-", "-q", "-"}, []string{"logs", "query", "-", "-q", `a = 1`}},
	}
	for name, c := range cases {
		if got := withStdinValues(c.argv, map[string]string{"query": "a = 1"}); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
