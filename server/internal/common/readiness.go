package common

import (
	"context"
	"errors"
	"sync/atomic"
)

var ErrDraining = errors.New("shutting down")

type Readiness struct {
	pinger   Pinger
	draining atomic.Bool
}

func NewReadiness(pinger Pinger) *Readiness {
	return &Readiness{pinger: pinger}
}

func (r *Readiness) Drain() {
	r.draining.Store(true)
}

func (r *Readiness) Ping(ctx context.Context) error {
	if r.draining.Load() {
		return ErrDraining
	}
	return r.pinger.Ping(ctx)
}
