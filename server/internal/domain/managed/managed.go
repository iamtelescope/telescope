package managed

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/common"
)

const MaxLen = 128

const Field = "manager"

type ElsewhereError struct {
	By string
}

func (e *ElsewhereError) Error() string {
	return "the object is managed by " + strconv.Quote(e.By)
}

type ignoreKey struct{}

func WithIgnore(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, ignoreKey{}, true)
}

func Ignored(ctx context.Context) bool {
	on, _ := ctx.Value(ignoreKey{}).(bool)
	return on
}

type impliedKey struct{}

func WithImplied(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, impliedKey{}, true)
}

func implied(ctx context.Context) bool {
	on, _ := ctx.Value(impliedKey{}).(bool)
	return on
}

func Clean(sent *string) error {
	if sent == nil {
		return nil
	}
	v := *sent
	if utf8.RuneCountInString(v) > MaxLen {
		return errors.New("must be at most 128 characters")
	}
	if strings.TrimSpace(v) != v {
		return errors.New("must not have leading or trailing whitespace")
	}
	for _, r := range v {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || common.IsInvisibleRune(r) {
			return errors.New("must not contain control or invisible characters")
		}
	}
	return nil
}

func Check(ctx context.Context, stored string) error {
	if stored == "" || Ignored(ctx) {
		return nil
	}
	return &ElsewhereError{By: stored}
}

func Next(ctx context.Context, stored string, sent *string) (string, error) {
	if sent == nil {
		return stored, Check(ctx, stored)
	}
	if *sent == stored && !implied(ctx) {
		return *sent, nil
	}
	return *sent, Check(ctx, stored)
}

func Initial(sent *string) string {
	if sent == nil {
		return ""
	}
	return *sent
}

func Audit(label string) *string {
	if label == "" {
		return nil
	}
	return &label
}
