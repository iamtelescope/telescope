package listing

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	DefaultLimit    = 25
	MaxLimit        = 200
	MaxSearchLength = 256
)

type Page struct {
	Limit  int
	Offset int
}

type Sort struct {
	Key  string
	Desc bool
}

type Result[T any] struct {
	Items []T
	Total int
}

type InvalidError struct {
	Field   string
	Message string
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("invalid %s: %s", e.Field, e.Message)
}

func Invalid(field, format string, args ...any) error {
	return &InvalidError{Field: field, Message: fmt.Sprintf(format, args...)}
}

func (p Page) Normalize() (Page, error) {
	if p.Limit < 0 {
		return Page{}, Invalid("limit", "must not be negative")
	}
	if p.Offset < 0 {
		return Page{}, Invalid("offset", "must not be negative")
	}
	switch {
	case p.Limit == 0:
		p.Limit = DefaultLimit
	case p.Limit > MaxLimit:
		p.Limit = MaxLimit
	}
	return p, nil
}

func NormalizeSearch(s string) (string, error) {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxSearchLength {
		return "", Invalid("q", "must be at most %d characters", MaxSearchLength)
	}
	return s, nil
}

func SortKey[K ~string](s Sort, allowed []K, fallback K) (K, error) {
	if s.Key == "" {
		return fallback, nil
	}
	for _, k := range allowed {
		if string(k) == s.Key {
			return k, nil
		}
	}
	return "", Invalid("sort", "unknown key %q", s.Key)
}
