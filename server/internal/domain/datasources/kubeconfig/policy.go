package kubeconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
)

type Policy struct {
	Enabled      bool
	AllowedPaths []string
}

func DefaultPolicy() Policy {
	return Policy{Enabled: true, AllowedPaths: []string{"~/.kube/config"}}
}

var ErrDisabled = errors.New("the kubeconfig auth mode is switched off in the server config (datasources.kubernetes.kubeconfig.enabled)")

var current atomic.Pointer[Policy]

func SetPolicy(p Policy) {
	p.AllowedPaths = slices.Clone(p.AllowedPaths)
	current.Store(&p)
}

func CurrentPolicy() Policy {
	if p := current.Load(); p != nil {
		return *p
	}
	return DefaultPolicy()
}

func (p Policy) ResolvePath(path string) (string, error) {
	if !p.Enabled {
		return "", ErrDisabled
	}
	if len(p.AllowedPaths) == 0 {
		return "", errors.New("no kubeconfig path is allowed: datasources.kubernetes.kubeconfig.allowed_paths is empty")
	}
	lexical, err := lexicalPath(path)
	if err != nil {
		return "", err
	}
	if !p.matches(lexical, lexicalPath) {
		return "", p.notAllowed()
	}
	real, err := filepath.EvalSymlinks(lexical)
	if err != nil {
		return "", errors.New("kubeconfig file could not be read")
	}
	if !p.matches(real, realMask) {
		return "", p.notAllowed()
	}
	return real, nil
}

func (p Policy) matches(path string, resolve func(string) (string, error)) bool {
	for _, mask := range p.AllowedPaths {
		pattern, err := resolve(mask)
		if err != nil {
			continue
		}
		if ok, _ := filepath.Match(pattern, path); ok {
			return true
		}
	}
	return false
}

func (p Policy) notAllowed() error {
	return fmt.Errorf("the path is outside the allowed paths: %s (datasources.kubernetes.kubeconfig.allowed_paths)", strings.Join(p.AllowedPaths, ", "))
}

func lexicalPath(path string) (string, error) {
	expanded := ExpandUser(path)
	if !filepath.IsAbs(expanded) {
		return "", errors.New("the path must be absolute or start with ~/")
	}
	return filepath.Clean(expanded), nil
}

func realMask(mask string) (string, error) {
	lexical, err := lexicalPath(mask)
	if err != nil {
		return "", err
	}
	parts := strings.Split(lexical, string(filepath.Separator))
	fixed := len(parts)
	for i, part := range parts {
		if strings.ContainsAny(part, `*?[\`) {
			fixed = i
			break
		}
	}
	prefix := strings.Join(parts[:fixed], string(filepath.Separator))
	if prefix == "" {
		prefix = string(filepath.Separator)
	}
	if real, err := filepath.EvalSymlinks(prefix); err == nil {
		prefix = real
	}
	return filepath.Join(append([]string{prefix}, parts[fixed:]...)...), nil
}

func ExpandUser(path string) string {
	if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
		return path
	}
	if len(path) >= 2 && path[0] == '~' && (path[1] == '/' || path[1] == os.PathSeparator) {
		if home, err := os.UserHomeDir(); err == nil {
			return home + path[1:]
		}
	}
	return path
}
