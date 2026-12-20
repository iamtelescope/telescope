package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestAnExportFileAppearsOnlyWhenItIsComplete(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "rows.csv")
	p, err := newPendingFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.f.WriteString("a,b\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the file is there before the export ends: %v", err)
	}
	if err := p.publish(); err != nil {
		t.Fatal(err)
	}
	p.discard()
	raw, err := os.ReadFile(dest)
	if err != nil || string(raw) != "a,b\n" {
		t.Fatalf("got %q, %v", raw, err)
	}
	if names := leftovers(t, dir); len(names) != 1 {
		t.Fatalf("files left: %v", names)
	}
	if _, err := newPendingFile(dest); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("an existing file must be refused, got %v", err)
	}
}

func TestAFailedExportLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	p, err := newPendingFile(filepath.Join(dir, "rows.csv"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.f.WriteString("partial"); err != nil {
		t.Fatal(err)
	}
	p.discard()
	if names := leftovers(t, dir); len(names) != 0 {
		t.Fatalf("files left: %v", names)
	}
}

func TestAnExportNeverReplacesAFileMadeWhileItRan(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "rows.csv")
	p, err := newPendingFile(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer p.discard()
	if err := os.WriteFile(dest, []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := p.publish(); err == nil {
		t.Fatal("publish replaced a file that appeared during the export")
	}
	raw, _ := os.ReadFile(dest)
	if string(raw) != "theirs" {
		t.Fatalf("the other file changed: %q", raw)
	}
}
