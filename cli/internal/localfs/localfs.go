package localfs

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type Tree struct {
	base string
	root *os.Root
}

func Open(base string) (*Tree, error) {
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, err
	}
	r, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	return &Tree{base: base, root: r}, nil
}

func OpenDir(base string) (*Tree, error) {
	r, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	return &Tree{base: base, root: r}, nil
}

func (t *Tree) Entry(rel string) (fs.FileInfo, error) {
	if err := t.check(rel); err != nil {
		return nil, err
	}
	st, err := t.root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	switch {
	case st.Mode()&fs.ModeSymlink != 0:
		return nil, fmt.Errorf("%s is a link; telescopectl does not follow links", t.Path(rel))
	case !st.IsDir() && !st.Mode().IsRegular():
		return nil, fmt.Errorf("%s is not a regular file or a directory", t.Path(rel))
	}
	return st, nil
}

func (t *Tree) ReadDir(rel string) ([]fs.DirEntry, error) {
	st, err := t.Entry(rel)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", t.Path(rel))
	}
	f, err := t.root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	again, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(st, again) {
		return nil, fmt.Errorf("%s changed while it was read", t.Path(rel))
	}
	return f.ReadDir(-1)
}

func (t *Tree) Close() error {
	return t.root.Close()
}

func (t *Tree) Path(rel string) string {
	return filepath.Join(t.base, rel)
}

func (t *Tree) check(rel string) error {
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("%s is outside %s", rel, t.base)
	}
	parts := strings.Split(filepath.Clean(rel), string(filepath.Separator))
	for i := 1; i < len(parts); i++ {
		dir := filepath.Join(parts[:i]...)
		st, err := t.root.Lstat(dir)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if st.Mode()&fs.ModeSymlink != 0 || !st.IsDir() {
			return fmt.Errorf("%s is not a plain directory; telescopectl does not follow links", t.Path(dir))
		}
	}
	return nil
}

func (t *Tree) stat(rel string) (fs.FileInfo, error) {
	if err := t.check(rel); err != nil {
		return nil, err
	}
	st, err := t.root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file; telescopectl does not follow links", t.Path(rel))
	}
	return st, nil
}

func (t *Tree) Mode(rel string) (fs.FileMode, bool, error) {
	st, err := t.stat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return st.Mode().Perm(), true, nil
}

func (t *Tree) Read(rel string, max int64) ([]byte, bool, error) {
	st, err := t.stat(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if max > 0 && st.Size() > max {
		return nil, false, fmt.Errorf("%s is larger than %d bytes", t.Path(rel), max)
	}
	f, err := t.root.OpenFile(rel, os.O_RDONLY, 0)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	again, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !os.SameFile(st, again) {
		return nil, false, fmt.Errorf("%s changed while it was read", t.Path(rel))
	}
	r := io.Reader(f)
	if max > 0 {
		r = io.LimitReader(f, max+1)
	}
	raw, err := io.ReadAll(r)
	if err != nil {
		return nil, false, err
	}
	if max > 0 && int64(len(raw)) > max {
		return nil, false, fmt.Errorf("%s is larger than %d bytes", t.Path(rel), max)
	}
	return raw, true, nil
}

func (t *Tree) Write(rel string, data []byte, perm fs.FileMode) error {
	if err := t.check(rel); err != nil {
		return err
	}
	if st, err := t.root.Lstat(rel); err == nil && !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file; telescopectl does not follow links", t.Path(rel))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(rel)
	if err := t.root.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := t.check(rel); err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+filepath.Base(rel)+"."+hex.EncodeToString(suffix[:])+".tmp")
	f, err := t.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer t.root.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return t.root.Rename(tmp, rel)
}

func (t *Tree) Remove(rel string) error {
	if _, err := t.stat(rel); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	return t.root.Remove(rel)
}

func (t *Tree) RemoveEmptyDir(rel string) {
	if t.check(rel) != nil {
		return
	}
	if st, err := t.root.Lstat(rel); err == nil && st.IsDir() {
		_ = t.root.Remove(rel)
	}
}
