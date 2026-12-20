//go:build unix

package manifest

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestAFIFOIsRefusedWithoutWaiting(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := syscall.Mkfifo(filepath.Join(dir, "m.yaml"), 0o600); err != nil {
		t.Skip(err)
	}
	if _, err := Read("m.yaml", nil); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("got %v", err)
	}
}
