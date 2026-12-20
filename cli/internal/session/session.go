package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/lock"
	"github.com/iamtelescope/telescope/cli/internal/oauth"
)

const (
	Margin   = time.Minute
	lockWait = 30 * time.Second
)

var ErrEnded = errors.New("the sign-in has ended")

var ErrChanged = errors.New("the sign-in of the context changed while the command ran; run the command again")

type Pin struct {
	Kind      string
	Server    string
	GRPC      string
	Plaintext bool
	Account   string
	Grant     string
}

func PinOf(c creds.Credential) Pin {
	return Pin{Kind: c.Kind, Server: c.Server, GRPC: c.GRPC, Plaintext: c.Plaintext, Account: c.Account, Grant: c.Grant}
}

type SaveError struct {
	Err error
}

func (e *SaveError) Error() string {
	return "the new tokens cannot be stored, so they were revoked: " + e.Err.Error()
}

func (e *SaveError) Unwrap() error { return e.Err }

type Session struct {
	Dir   string
	Name  string
	Store creds.Store
	OAuth *oauth.Client
	Now   func() time.Time
	Pin   *Pin

	mu   sync.Mutex
	last string
}

func LockPath(dir, name string) string {
	return filepath.Join(dir, "locks", name+".lock")
}

func (s *Session) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Session) Last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

func (s *Session) remember(token string) string {
	s.mu.Lock()
	s.last = token
	s.mu.Unlock()
	return token
}

func (s *Session) Credential() (creds.Credential, error) {
	return s.Store.Get(s.Name)
}

func (s *Session) get() (creds.Credential, error) {
	c, err := s.Store.Get(s.Name)
	if err != nil {
		return creds.Credential{}, err
	}
	if s.Pin != nil && PinOf(c) != *s.Pin {
		return creds.Credential{}, ErrChanged
	}
	return c, nil
}

func (s *Session) Token(ctx context.Context) (string, error) {
	c, err := s.get()
	if err != nil {
		return "", err
	}
	if c.Fresh(s.now(), Margin) {
		return s.remember(c.Access), nil
	}
	return s.refresh(ctx, "")
}

func (s *Session) Renew(ctx context.Context, rejected string) (string, error) {
	c, err := s.get()
	if err != nil {
		return "", err
	}
	if c.Access != rejected && c.Fresh(s.now(), Margin) {
		return s.remember(c.Access), nil
	}
	if c.Kind == creds.KindKey {
		return "", ErrEnded
	}
	return s.refresh(ctx, rejected)
}

func (s *Session) refresh(ctx context.Context, rejected string) (string, error) {
	l, err := lock.Acquire(ctx, LockPath(s.Dir, s.Name), lockWait)
	if err != nil {
		return "", fmt.Errorf("cannot lock the sign-in of %q: %w", s.Name, err)
	}
	defer l.Release()
	c, err := s.get()
	if err != nil {
		return "", err
	}
	if c.Access != rejected && c.Fresh(s.now(), Margin) {
		return s.remember(c.Access), nil
	}
	if c.Kind != creds.KindOAuth || c.Refresh == "" {
		return "", ErrEnded
	}
	t, err := s.OAuth.Refresh(ctx, c.TokenURL, c.Resource, c.Refresh)
	if oauth.IsCode(err, "invalid_grant") {
		return "", ErrEnded
	}
	if err != nil {
		return "", err
	}
	c.Access, c.Refresh = t.AccessToken, t.RefreshToken
	c.AccessExpires = s.now().Add(time.Duration(t.ExpiresIn) * time.Second)
	if err := s.Store.Set(s.Name, c); err != nil {
		revoke, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		_ = s.OAuth.Revoke(revoke, c.RevokeURL, t.RefreshToken)
		return "", &SaveError{Err: err}
	}
	return s.remember(c.Access), nil
}
