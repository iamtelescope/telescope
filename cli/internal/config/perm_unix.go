//go:build !windows

package config

import "os"

func ownerOnly(f *os.File) error {
	return f.Chmod(0o600)
}
