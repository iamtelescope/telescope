package kubeconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeFile(t *testing.T, path, content string) string {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestPolicy_DefaultAllowsOnlyTheUserKubeconfig(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeFile(t, filepath.Join(home, ".kube", "config"), "apiVersion: v1")
	writeFile(t, filepath.Join(home, ".kube", "other"), "apiVersion: v1")

	p := DefaultPolicy()
	_, err := p.ResolvePath("~/.kube/config")
	require.NoError(t, err)
	_, err = p.ResolvePath(filepath.Join(home, ".kube", "config"))
	require.NoError(t, err, "an absolute path to the same file is the same file")

	_, err = p.ResolvePath("~/.kube/other")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "outside the allowed paths: ~/.kube/config")
}

func TestPolicy_Disabled(t *testing.T) {
	_, err := Policy{AllowedPaths: []string{"/"}}.ResolvePath("/etc/hosts")
	assert.ErrorIs(t, err, ErrDisabled)
}

func TestPolicy_NoMasksAllowNoPath(t *testing.T) {
	_, err := Policy{Enabled: true}.ResolvePath("/etc/hosts")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "allowed_paths is empty")
}

func TestPolicy_RelativePathIsRefused(t *testing.T) {
	_, err := Policy{Enabled: true, AllowedPaths: []string{"/*"}}.ResolvePath("config")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "absolute")
}

func TestPolicy_DotDotDoesNotLeaveTheMask(t *testing.T) {
	dir := t.TempDir()
	allowed := filepath.Join(dir, "allowed")
	writeFile(t, filepath.Join(allowed, "config"), "apiVersion: v1")
	writeFile(t, filepath.Join(dir, "secret"), "not for you")
	p := Policy{Enabled: true, AllowedPaths: []string{filepath.Join(allowed, "*")}}

	_, err := p.ResolvePath(filepath.Join(allowed, "sub", "..", "config"))
	require.NoError(t, err)

	_, err = p.ResolvePath(filepath.Join(allowed, "..", "secret"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "outside the allowed paths")
}

func TestPolicy_SymlinkDoesNotLeaveTheMask(t *testing.T) {
	dir := t.TempDir()
	allowed := filepath.Join(dir, "allowed")
	secret := writeFile(t, filepath.Join(dir, "secret"), "not for you")
	require.NoError(t, os.MkdirAll(allowed, 0o700))
	require.NoError(t, os.Symlink(secret, filepath.Join(allowed, "config")))
	p := Policy{Enabled: true, AllowedPaths: []string{filepath.Join(allowed, "*")}}

	_, err := p.ResolvePath(filepath.Join(allowed, "config"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "outside the allowed paths")
}

func TestPolicy_AMaskThatIsASymlinkAllowsItsTarget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	target := writeFile(t, filepath.Join(home, "dotfiles", "kube"), "apiVersion: v1")
	require.NoError(t, os.MkdirAll(filepath.Join(home, ".kube"), 0o700))
	require.NoError(t, os.Symlink(target, filepath.Join(home, ".kube", "config")))

	real, err := DefaultPolicy().ResolvePath("~/.kube/config")
	require.NoError(t, err)
	want, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	assert.Equal(t, want, real, "the file read is the one the check resolved")

	_, err = DefaultPolicy().ResolvePath(target)
	assert.Error(t, err, "the target is reached only through the allowed name")
}

func TestPolicy_GlobDoesNotCrossADirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.yaml"), "apiVersion: v1")
	writeFile(t, filepath.Join(dir, "sub", "b.yaml"), "apiVersion: v1")
	p := Policy{Enabled: true, AllowedPaths: []string{filepath.Join(dir, "*.yaml")}}

	_, err := p.ResolvePath(filepath.Join(dir, "a.yaml"))
	require.NoError(t, err)
	_, err = p.ResolvePath(filepath.Join(dir, "sub", "b.yaml"))
	assert.Error(t, err)
}

func TestPolicy_AMissingFileOutsideTheMasksLooksLikeAnyOther(t *testing.T) {
	dir := t.TempDir()
	p := Policy{Enabled: true, AllowedPaths: []string{filepath.Join(dir, "config")}}

	_, missing := p.ResolvePath("/does/not/exist")
	_, present := p.ResolvePath("/etc/hosts")
	require.Error(t, missing)
	require.Error(t, present)
	assert.Equal(t, present.Error(), missing.Error(),
		"a path outside the masks must not tell whether a file is there")

	_, err := p.ResolvePath(filepath.Join(dir, "config"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "could not be read")
}
