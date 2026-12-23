package conditional

import (
	"context"
	"errors"
)

var ErrEtagMismatch = errors.New("the object has changed since it was read")

type validateOnlyKey struct{}

func WithValidateOnly(ctx context.Context, on bool) context.Context {
	if !on {
		return ctx
	}
	return context.WithValue(ctx, validateOnlyKey{}, true)
}

func Persist(ctx context.Context) context.Context {
	return context.WithValue(ctx, validateOnlyKey{}, false)
}

func ValidateOnly(ctx context.Context) bool {
	on, _ := ctx.Value(validateOnlyKey{}).(bool)
	return on
}

func Check(sent, current string) error {
	if sent != "" && sent != current {
		return ErrEtagMismatch
	}
	return nil
}
