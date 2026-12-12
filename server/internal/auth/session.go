package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/store"
)

const (
	sessionLifetime = 14 * 24 * time.Hour

	sessionKeyBytes = 32
)

func SessionLifetime() time.Duration { return sessionLifetime }

func NewSessionKey() (string, error) {
	b := make([]byte, sessionKeyBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("auth: read session key: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func CreateSession(ctx context.Context, s store.Store, userID int64) (store.Session, error) {
	key, err := NewSessionKey()
	if err != nil {
		return store.Session{}, err
	}
	now := time.Now().UTC()
	expiresAt := now.Add(sessionLifetime)
	err = s.CreateSession(ctx, store.CreateSessionParams{
		ID:         common.HashSecret(key),
		UserID:     userID,
		CreatedAt:  now,
		ExpiresAt:  expiresAt,
		LastSeenAt: now,
	})
	if err != nil {
		return store.Session{}, fmt.Errorf("auth: create session: %w", err)
	}
	return store.Session{
		ID:         key,
		UserID:     userID,
		CreatedAt:  now,
		ExpiresAt:  expiresAt,
		LastSeenAt: now,
	}, nil
}

func LoadSession(ctx context.Context, s store.Store, key string) (*store.Session, *store.User, error) {
	id := common.HashSecret(key)
	sess, u, err := s.GetSessionWithUser(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	if time.Now().UTC().After(sess.ExpiresAt) {
		_ = s.DeleteSession(ctx, id)
		return nil, nil, nil
	}
	if !u.IsActive || u.Kind != store.UserKindUser {
		return nil, nil, nil
	}
	return &sess, &u, nil
}
