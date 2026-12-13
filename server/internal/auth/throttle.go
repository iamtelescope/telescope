package auth

import (
	"context"
	"time"

	"github.com/iamtelescope/telescope/internal/store"
)

type ThrottleRule struct {
	Name   string
	Max    int
	Window time.Duration
}

type Throttle struct {
	store store.Store
	key   []byte
}

func NewThrottle(s store.Store, key []byte) *Throttle {
	return &Throttle{store: s, key: key}
}

func (t *Throttle) TakeAddr(ctx context.Context, rule ThrottleRule, addr string) (bool, error) {
	return t.take(ctx, rule, rule.Name+":"+AddrAttemptKey(t.key, addr))
}

func (t *Throttle) TakeUser(ctx context.Context, rule ThrottleRule, username string) (bool, error) {
	return t.take(ctx, rule, rule.Name+":"+userAttemptKey(username))
}

func (t *Throttle) take(ctx context.Context, rule ThrottleRule, key string) (bool, error) {
	now := time.Now().UTC()
	windowStart := now.Truncate(rule.Window)
	count, err := t.store.CountLoginAttempts(ctx, key, windowStart)
	if err != nil {
		return false, err
	}
	if count >= rule.Max {
		return false, nil
	}
	taken, err := t.store.IncrLoginAttempts(ctx, key, windowStart, now.Add(-attemptRetention))
	if err != nil {
		return false, err
	}
	return taken <= rule.Max, nil
}
