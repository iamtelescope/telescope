package session

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/iamtelescope/telescope/cli/internal/creds"
	"github.com/iamtelescope/telescope/cli/internal/oauth"
)

type memory struct {
	mu   sync.Mutex
	data map[string]creds.Credential
	fail error
}

func (m *memory) Get(name string) (creds.Credential, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.data[name]
	if !ok {
		return creds.Credential{}, creds.ErrNotFound
	}
	return c, nil
}

func (m *memory) Set(name string, c creds.Credential) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail != nil {
		return m.fail
	}
	m.data[name] = c
	return nil
}

func (m *memory) Delete(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.data, name)
	return nil
}

type tokenServer struct {
	refreshes atomic.Int32
	revoked   atomic.Value
	answer    string
	srv       *httptest.Server
}

func newTokenServer(t *testing.T) *tokenServer {
	ts := &tokenServer{answer: `{"access_token":"new_access","refresh_token":"new_refresh","expires_in":3600}`}
	ts.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/token":
			ts.refreshes.Add(1)
			if r.PostForm.Get("refresh_token") != "old_refresh" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			_, _ = w.Write([]byte(ts.answer))
		case "/revoke":
			ts.revoked.Store(r.PostForm.Get("token"))
		}
	}))
	t.Cleanup(ts.srv.Close)
	return ts
}

func expired(ts *tokenServer, now time.Time) creds.Credential {
	return creds.Credential{
		Kind: creds.KindOAuth, Access: "old_access", AccessExpires: now.Add(30 * time.Second), Refresh: "old_refresh",
		TokenURL: ts.srv.URL + "/token", RevokeURL: ts.srv.URL + "/revoke", Resource: "http://x/grpc",
	}
}

func newSession(t *testing.T, store creds.Store, now time.Time) *Session {
	return &Session{Dir: t.TempDir(), Name: "prod", Store: store, OAuth: oauth.New("test"), Now: func() time.Time { return now }}
}

func TestAFreshTokenIsUsedAsIs(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	c := expired(ts, now)
	c.AccessExpires = now.Add(time.Hour)
	s := newSession(t, &memory{data: map[string]creds.Credential{"prod": c}}, now)
	got, err := s.Token(context.Background())
	if err != nil || got != "old_access" || ts.refreshes.Load() != 0 {
		t.Fatalf("got %q %v, %d refreshes", got, err, ts.refreshes.Load())
	}
}

func TestManyCallersRefreshOnce(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	store := &memory{data: map[string]creds.Credential{"prod": expired(ts, now)}}
	dir := t.TempDir()
	var wg sync.WaitGroup
	results := make([]string, 5)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := &Session{Dir: dir, Name: "prod", Store: store, OAuth: oauth.New("test"), Now: func() time.Time { return now }}
			results[i], _ = s.Token(context.Background())
		}()
	}
	wg.Wait()
	if n := ts.refreshes.Load(); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
	for i, r := range results {
		if r != "new_access" {
			t.Errorf("caller %d got %q", i, r)
		}
	}
	if c, _ := store.Get("prod"); c.Refresh != "new_refresh" || !c.AccessExpires.After(now.Add(59*time.Minute)) {
		t.Errorf("stored %+v", c)
	}
}

func TestAPairThatCannotBeStoredIsRevoked(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	store := &memory{data: map[string]creds.Credential{"prod": expired(ts, now)}}
	store.fail = errors.New("keychain locked")
	_, err := newSession(t, store, now).Token(context.Background())
	var save *SaveError
	if !errors.As(err, &save) {
		t.Fatalf("got %v", err)
	}
	if got := ts.revoked.Load(); got != "new_refresh" {
		t.Errorf("revoked %v", got)
	}
}

func TestAnEndedSignIn(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	c := expired(ts, now)
	c.Refresh = "used"
	_, err := newSession(t, &memory{data: map[string]creds.Credential{"prod": c}}, now).Token(context.Background())
	if !errors.Is(err, ErrEnded) {
		t.Fatalf("got %v", err)
	}
}

func TestRenewTakesWhatAnotherProcessStored(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	c := expired(ts, now)
	c.Access, c.AccessExpires = "other_process", now.Add(time.Hour)
	s := newSession(t, &memory{data: map[string]creds.Credential{"prod": c}}, now)
	got, err := s.Renew(context.Background(), "rejected")
	if err != nil || got != "other_process" || ts.refreshes.Load() != 0 {
		t.Fatalf("got %q %v", got, err)
	}
	got, err = s.Renew(context.Background(), "other_process")
	if err != nil || got != "new_access" || ts.refreshes.Load() != 1 {
		t.Fatalf("a rejected token that looks fresh is refreshed with the refresh token: %q %v", got, err)
	}
}

func TestAKeyIsNeverRefreshed(t *testing.T) {
	s := newSession(t, &memory{data: map[string]creds.Credential{"prod": {Kind: creds.KindKey, Access: "tlsc_k"}}}, time.Now())
	if got, err := s.Token(context.Background()); err != nil || got != "tlsc_k" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err := s.Renew(context.Background(), "tlsc_k"); !errors.Is(err, ErrEnded) {
		t.Fatalf("got %v", err)
	}
}

func TestAPinnedSessionNeverUsesTheSignInThatReplacedIt(t *testing.T) {
	ts := newTokenServer(t)
	now := time.Now()
	a := expired(ts, now)
	a.AccessExpires, a.Server, a.GRPC, a.Account, a.Grant = now.Add(time.Hour), "https://a", "https://a:9900", "alice", "g1"
	store := &memory{data: map[string]creds.Credential{"prod": a}}
	s := newSession(t, store, now)
	pin := PinOf(a)
	s.Pin = &pin
	if got, err := s.Token(context.Background()); err != nil || got != "old_access" {
		t.Fatalf("got %q %v", got, err)
	}

	b := a
	b.Server, b.GRPC, b.Access = "https://b", "https://b:9900", "key_of_b"
	store.data["prod"] = b
	if got, err := s.Token(context.Background()); !errors.Is(err, ErrChanged) || got != "" {
		t.Fatalf("token: got %q %v", got, err)
	}
	if got, err := s.Renew(context.Background(), "old_access"); !errors.Is(err, ErrChanged) || got != "" {
		t.Fatalf("renew: got %q %v", got, err)
	}

	c := a
	c.Grant, c.Access = "g2", "token_of_another_grant"
	store.data["prod"] = c
	if _, err := s.Token(context.Background()); !errors.Is(err, ErrChanged) {
		t.Fatalf("another grant: %v", err)
	}
}
