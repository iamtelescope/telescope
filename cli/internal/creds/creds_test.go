package creds

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/iamtelescope/telescope/cli/internal/config"
)

func sample() Credential {
	return Credential{
		Kind: KindOAuth, Server: "https://t.example.com", GRPC: "https://t.example.com:9900",
		Access: "tlsc_a", AccessExpires: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), Refresh: "tlsr_r",
	}
}

func roundTrip(t *testing.T, s Store) {
	t.Helper()
	if _, err := s.Get("prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty: %v", err)
	}
	if err := s.Set("prod", sample()); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get("prod")
	if err != nil || got != sample() {
		t.Fatalf("got %+v %v", got, err)
	}
	if err := s.Delete("prod"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("prod"); err != nil {
		t.Fatalf("a second delete: %v", err)
	}
	if _, err := s.Get("prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestKeychain(t *testing.T) {
	keyring.MockInit()
	roundTrip(t, Keychain{Dir: "/a"})
}

func TestKeychainKeepsConfigDirsApart(t *testing.T) {
	keyring.MockInit()
	a, b := Keychain{Dir: "/a"}, Keychain{Dir: "/b"}
	if err := a.Set("prod", sample()); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Get("prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another config dir sees the sign-in: %v", err)
	}
}

func TestKeychainFailureIsNamed(t *testing.T) {
	keyring.MockInitWithError(errors.New("locked"))
	var unavailable *UnavailableError
	if err := (Keychain{}).Set("prod", sample()); !errors.As(err, &unavailable) {
		t.Fatalf("got %v", err)
	}
}

func TestFileStore(t *testing.T) {
	dir := t.TempDir()
	s := FileStore{Dir: filepath.Join(dir, "credentials")}
	roundTrip(t, s)
	if err := s.Set("prod", sample()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dir, "credentials", "prod.json"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if err := s.Set("../escape", sample()); err == nil {
		t.Error("a context name leaves the directory")
	}
}

func TestOpenPicksTheStorageOfTheContext(t *testing.T) {
	if _, ok := Open("/x", config.Context{Name: "a"}).(Keychain); !ok {
		t.Error("the keychain is the default")
	}
	if s, ok := Open("/x", config.Context{Name: "a", Storage: config.StorageFile}).(FileStore); !ok || s.Dir != filepath.Join("/x", "credentials") {
		t.Errorf("file: %+v", s)
	}
}

func TestFresh(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	c := Credential{Kind: KindOAuth, Access: "a", AccessExpires: now.Add(2 * time.Minute)}
	if !c.Fresh(now, time.Minute) {
		t.Error("two minutes left is fresh")
	}
	if c.Fresh(now.Add(90*time.Second), time.Minute) {
		t.Error("less than the margin left is not")
	}
	if !(Credential{Kind: KindKey, Access: "tlsc_x"}).Fresh(now, time.Minute) {
		t.Error("a key does not expire here")
	}
}
