package patch

import (
	"slices"
	"strings"
)

type Mask struct {
	all   bool
	paths []string
}

func All() Mask {
	return Mask{all: true}
}

func Of(paths ...string) Mask {
	return Mask{paths: slices.Compact(slices.Sorted(slices.Values(paths)))}
}

func (m Mask) IsAll() bool {
	return m.all
}

func (m Mask) Paths() []string {
	return slices.Clone(m.paths)
}

func (m Mask) Has(path string) bool {
	if m.all {
		return true
	}
	for _, p := range m.paths {
		if p == path || strings.HasPrefix(path, p+".") {
			return true
		}
	}
	return false
}

func (m Mask) Under(prefix string) bool {
	if m.all {
		return true
	}
	for _, p := range m.paths {
		if p == prefix || strings.HasPrefix(p, prefix+".") || strings.HasPrefix(prefix, p+".") {
			return true
		}
	}
	return false
}

func Set[T any](m Mask, path string, dst *T, src T) {
	if m.Has(path) {
		*dst = src
	}
}
