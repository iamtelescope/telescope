package common

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

type pingFunc func(context.Context) error

func (f pingFunc) Ping(ctx context.Context) error { return f(ctx) }

func TestReadiness_PingsUntilDraining(t *testing.T) {
	down := errors.New("db down")
	var answer error
	r := NewReadiness(pingFunc(func(context.Context) error { return answer }))

	assert.NoError(t, r.Ping(context.Background()))
	answer = down
	assert.ErrorIs(t, r.Ping(context.Background()), down)

	answer = nil
	r.Drain()
	assert.ErrorIs(t, r.Ping(context.Background()), ErrDraining, "draining wins over a healthy database")
}
