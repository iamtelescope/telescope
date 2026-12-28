package cmd

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"

	"github.com/iamtelescope/telescope/cli/internal/manifest"
)

const newerManifest = `apiVersion: telescope/v1
kind: Connection
metadata:
  slug: prod
spec:
  name: Prod
  clickhouse:
    host: ch
    port: 9440
`

func TestFieldOfANewerServerIsNeitherShownNorReset(t *testing.T) {
	docs, err := manifest.Parse([]byte(newerManifest), "m.yaml", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tg, err := newTarget(docs[0], manifest.Refs{})
	if err != nil {
		t.Fatal(err)
	}
	current := &telescopev1.Connection{
		Slug: "prod", Name: "Prod", Etag: "e1",
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Host: "ch", Port: 9440}},
	}
	unknown := protowire.AppendTag(nil, 9999, protowire.BytesType)
	unknown = protowire.AppendString(unknown, "a field of a newer server")
	current.ProtoReflect().SetUnknown(unknown)
	tg.current = current

	c, err := tg.compare()
	if err != nil {
		t.Fatal(err)
	}
	if !c.empty() {
		t.Fatalf("a field the client does not know shows as a change: %+v", c)
	}

	s := &State{}
	req := s.writeRequest(mustMethod(tg.spec.Update), tg, applyOpts{}, true).(*telescopev1.UpdateConnectionRequest)
	if len(req.GetConnection().ProtoReflect().GetUnknown()) != 0 {
		t.Fatal("the update sends back the unknown field")
	}
	paths := req.GetUpdateMask().GetPaths()
	if len(paths) == 0 || slices.Contains(paths, "*") {
		t.Fatalf("the update mask must name each field it writes, got %v", paths)
	}
	for _, p := range paths {
		if strings.Contains(p, "9999") || strings.HasPrefix(p, "slug") || p == "etag" {
			t.Fatalf("the mask names %q", p)
		}
	}
	if req.GetConnection().GetEtag() != "e1" {
		t.Fatalf("the update carries etag %q, want the one read", req.GetConnection().GetEtag())
	}
}

func TestDiffDoesNotAskTheServerAboutAnObjectThatNeedsANewOne(t *testing.T) {
	docs, err := manifest.Parse([]byte("apiVersion: telescope/v1\nkind: Source\nmetadata:\n  slug: app\nspec:\n  name: App\n  connection: fresh\n"), "m.yaml", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tg, err := newTarget(docs[0], manifest.Refs{})
	if err != nil {
		t.Fatal(err)
	}
	tg.current = &telescopev1.Source{Slug: "app", Name: "App", Connection: "old", Permissions: []string{"read", "edit"}}
	c, err := (&State{}).compareOnServer(t.Context(), nil, tg, map[string]bool{"Connection fresh": true})
	if err != nil {
		t.Fatal(err)
	}
	if c.empty() || !strings.Contains(c.Note, "Connection fresh does not exist yet") {
		t.Fatalf("want a difference and a note about the new connection, got %+v", c)
	}
}

func TestTheDiffOfTwoSmallTextsIsLineByLine(t *testing.T) {
	got := lineDiff([]string{"a: 1", "b: 2", "c: 3"}, []string{"a: 1", "b: 5", "c: 3"})
	want := []string{"  a: 1", "- b: 2", "+ b: 5", "  c: 3"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTheDiffOfTwoHugeTextsDoesNotBuildTheTable(t *testing.T) {
	lines := func(n int, prefix string) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = prefix + strings.Repeat("x", i%7)
		}
		return out
	}
	a, b := lines(100_000, "a"), lines(100_000, "b")
	got := lineDiff(a, b)
	if len(got) != len(a)+len(b) {
		t.Fatalf("got %d lines, want %d", len(got), len(a)+len(b))
	}
	if got[0] != "- "+a[0] || got[len(a)] != "+ "+b[0] || got[len(got)-1] != "+ "+b[len(b)-1] {
		t.Fatalf("the old text must come whole and then the new one: %q %q %q", got[0], got[len(a)], got[len(got)-1])
	}
}
