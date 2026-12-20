package cmd

import (
	"bytes"
	"regexp"
	"strings"
	"testing"

	"github.com/iamtelescope/telescope/cli/internal/skills"
)

var commandSpan = regexp.MustCompile("`(telescopectl [^`]+)`")

func words(line string) []string {
	var out []string
	var cur strings.Builder
	quote := byte(0)
	for i := 0; i < len(line); i++ {
		ch := line[i]
		switch {
		case quote != 0 && ch == quote:
			quote = 0
		case quote != 0:
			cur.WriteByte(ch)
		case ch == '\'' || ch == '"':
			quote = ch
		case ch == ' ':
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteByte(ch)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func TestSkillsNameOnlyCommandsAndFlagsThatExist(t *testing.T) {
	var out, errOut bytes.Buffer
	root, _ := NewRoot(&Env{In: strings.NewReader(""), Out: &out, Err: &errOut, Getenv: func(string) string { return "" }})
	checked := 0
	for _, f := range skills.Files() {
		if !strings.HasPrefix(string(f.Content), "---\nname: ") {
			t.Errorf("%s: a skill starts with front matter and its name", f.Path)
		}
		for _, m := range commandSpan.FindAllStringSubmatch(string(f.Content), -1) {
			line := m[1]
			if strings.Contains(line, "<") {
				continue
			}
			args := words(line)[1:]
			if i := strings.Index(line, " > "); i >= 0 {
				args = words(line[:i])[1:]
			}
			c, rest, err := root.Find(args)
			if err != nil || c == root {
				t.Errorf("%s: %q names no command", f.Path, line)
				continue
			}
			for _, a := range rest {
				if !strings.HasPrefix(a, "-") {
					continue
				}
				flag := strings.TrimLeft(strings.SplitN(a, "=", 2)[0], "-")
				if c.Flags().Lookup(flag) == nil && c.InheritedFlags().Lookup(flag) == nil && c.PersistentFlags().Lookup(flag) == nil && root.PersistentFlags().Lookup(flag) == nil {
					if len(flag) == 1 && c.Flags().ShorthandLookup(flag) != nil {
						continue
					}
					t.Errorf("%s: %q: %s has no flag --%s", f.Path, line, c.CommandPath(), flag)
				}
			}
			checked++
		}
	}
	if checked < 30 {
		t.Fatalf("only %d commands checked; the skills name more", checked)
	}
}

func TestAClientNotOnPathGetsTheCommandToRun(t *testing.T) {
	s := &State{}
	c := newMCP(s)
	err := s.runClient(c, []string{"telescopectl-no-such-client", "mcp", "add", "x"})
	if err == nil || !strings.Contains(err.Error(), "telescopectl-no-such-client is not on PATH. Run this yourself: telescopectl-no-such-client mcp add x") {
		t.Fatalf("got %v", err)
	}
}
