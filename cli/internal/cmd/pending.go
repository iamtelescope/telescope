package cmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

type pendingFile struct {
	f    *os.File
	dest string
	done bool
}

func newPendingFile(dest string) (*pendingFile, error) {
	if _, err := os.Lstat(dest); err == nil {
		return nil, fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	f, err := os.CreateTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".*.part")
	if err != nil {
		return nil, err
	}
	return &pendingFile{f: f, dest: dest}, nil
}

func (p *pendingFile) publish() error {
	if err := p.f.Sync(); err != nil {
		return err
	}
	if err := p.f.Close(); err != nil {
		return err
	}
	err := os.Link(p.f.Name(), p.dest)
	if err != nil && !errors.Is(err, fs.ErrExist) {
		if _, serr := os.Lstat(p.dest); errors.Is(serr, fs.ErrNotExist) {
			err = os.Rename(p.f.Name(), p.dest)
		}
	}
	if err != nil {
		return err
	}
	p.done = true
	_ = os.Remove(p.f.Name())
	return nil
}

func (p *pendingFile) discard() {
	if p.done {
		return
	}
	_ = p.f.Close()
	_ = os.Remove(p.f.Name())
}
