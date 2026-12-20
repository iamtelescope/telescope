package config

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

type Context struct {
	Name      string   `yaml:"name"`
	Server    string   `yaml:"server,omitempty"`
	GRPC      string   `yaml:"grpc"`
	Plaintext bool     `yaml:"plaintext,omitempty"`
	User      string   `yaml:"user,omitempty"`
	Storage   string   `yaml:"storage,omitempty"`
	AllowEnv  []string `yaml:"allow-env,omitempty"`
	AllowFile []string `yaml:"allow-file,omitempty"`
}

const StorageFile = "file"

type File struct {
	CurrentContext string              `yaml:"current-context,omitempty"`
	Contexts       []Context           `yaml:"contexts,omitempty"`
	Aliases        map[string][]string `yaml:"aliases,omitempty"`
}

type Getenv func(string) string

func Dir(getenv Getenv) (string, error) {
	if d := getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "telescope"), nil
	}
	if runtime.GOOS == "windows" {
		d, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(d, "telescope"), nil
	}
	home := getenv("HOME")
	if home == "" {
		h, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		home = h
	}
	return filepath.Join(home, ".config", "telescope"), nil
}

func Path(getenv Getenv) (string, error) {
	dir, err := Dir(getenv)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.yaml"), nil
}

type FileError struct {
	Path string
	Err  error
}

func (e *FileError) Error() string { return fmt.Sprintf("%s: %v", e.Path, e.Err) }

func (e *FileError) Unwrap() error { return e.Err }

func Load(path string) (File, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, &FileError{Path: path, Err: err}
	}
	var f File
	dec := yaml.NewDecoder(strings.NewReader(string(raw)))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
		return File{}, &FileError{Path: path, Err: err}
	}
	seen := map[string]bool{}
	for _, c := range f.Contexts {
		if c.Name == "" {
			return File{}, &FileError{Path: path, Err: errors.New("a context has no name")}
		}
		if seen[c.Name] {
			return File{}, &FileError{Path: path, Err: fmt.Errorf("context %q is listed twice", c.Name)}
		}
		seen[c.Name] = true
		if err := ValidName(c.Name); err != nil {
			return File{}, &FileError{Path: path, Err: err}
		}
		if _, err := ParseGRPC(c.GRPC, c.Plaintext); err != nil {
			return File{}, &FileError{Path: path, Err: fmt.Errorf("context %q: %w", c.Name, err)}
		}
		if c.Storage != "" && c.Storage != StorageFile {
			return File{}, &FileError{Path: path, Err: fmt.Errorf("context %q: storage must be empty (the keychain) or %q", c.Name, StorageFile)}
		}
	}
	for name, args := range f.Aliases {
		if err := ValidName(name); err != nil {
			return File{}, &FileError{Path: path, Err: fmt.Errorf("alias: %w", err)}
		}
		if len(args) == 0 {
			return File{}, &FileError{Path: path, Err: fmt.Errorf("alias %q is empty", name)}
		}
	}
	return f, nil
}

func ValidName(name string) error {
	if name == "" || len(name) > 63 {
		return fmt.Errorf("name %q must have 1 to 63 characters", name)
	}
	for i, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || (i > 0 && (r == '-' || r == '_' || r == '.'))
		if !ok {
			return fmt.Errorf("name %q may have only letters, digits, and - _ . after the first character", name)
		}
	}
	return nil
}

func Save(path string, f File) error {
	raw, err := yaml.Marshal(f)
	if err != nil {
		return err
	}
	return WriteFile(path, raw)
}

func WriteFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := ownerOnly(tmp); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func (f *File) Find(name string) int {
	for i, c := range f.Contexts {
		if c.Name == name {
			return i
		}
	}
	return -1
}

var ErrNoContext = errors.New("no context")

type NotFoundError struct {
	Name string
}

func (e *NotFoundError) Error() string { return fmt.Sprintf("context %q does not exist", e.Name) }

func (f File) Resolve(name string) (Context, error) {
	if name == "" {
		name = f.CurrentContext
	}
	if name == "" {
		return Context{}, ErrNoContext
	}
	for _, c := range f.Contexts {
		if c.Name == name {
			return c, nil
		}
	}
	return Context{}, &NotFoundError{Name: name}
}

type Target struct {
	Addr     string
	Insecure bool
}

func ParseGRPC(raw string, plaintext bool) (Target, error) {
	if raw == "" {
		return Target{}, errors.New("grpc is empty")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, fmt.Errorf("grpc %q is not a URL: %w", raw, err)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return Target{}, fmt.Errorf("grpc %q must be scheme://host:port and nothing more", raw)
	}
	host := u.Hostname()
	if host == "" {
		return Target{}, fmt.Errorf("grpc %q has no host", raw)
	}
	port := u.Port()
	switch u.Scheme {
	case "https":
		if port == "" {
			port = "443"
		}
		return Target{Addr: net.JoinHostPort(host, port)}, nil
	case "http":
		if !Loopback(host) && !plaintext {
			return Target{}, fmt.Errorf("grpc %q: plain http is allowed only on a loopback address; use https, or sign in again with --plaintext", raw)
		}
		if port == "" {
			port = "80"
		}
		return Target{Addr: net.JoinHostPort(host, port), Insecure: true}, nil
	}
	return Target{}, fmt.Errorf("grpc %q: the scheme must be https, or http on a loopback address", raw)
}

func Loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func OwnerOnlyFile(f *os.File) error {
	return ownerOnly(f)
}
