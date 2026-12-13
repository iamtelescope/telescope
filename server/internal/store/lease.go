package store

import (
	"errors"
	"time"
)

var ErrLeaseLost = errors.New("store: background lease is no longer held")

type BackgroundLease struct {
	Kind       string    `db:"kind"`
	Scope      string    `db:"scope"`
	Owner      string    `db:"owner"`
	AcquiredAt time.Time `db:"acquired_at"`
	RenewedAt  time.Time `db:"renewed_at"`
	ExpiresAt  time.Time `db:"expires_at"`
}

type LeaseFence struct {
	Kind  string
	Scope string
	Owner string
}
