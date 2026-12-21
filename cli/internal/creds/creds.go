package creds

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"

	"github.com/iamtelescope/telescope/cli/internal/config"
)

const (
	KindOAuth = "oauth"
	KindKey   = "key"

	service = "telescopectl"
)

type Credential struct {
	Kind          string    `json:"kind"`
	Server        string    `json:"server,omitempty"`
	Issuer        string    `json:"issuer,omitempty"`
	Resource      string    `json:"resource,omitempty"`
	GRPC          string    `json:"grpc"`
	Plaintext     bool      `json:"plaintext,omitempty"`
	Account       string    `json:"account,omitempty"`
	ClientID      string    `json:"client_id,omitempty"`
	TokenURL      string    `json:"token_url,omitempty"`
	RevokeURL     string    `json:"revoke_url,omitempty"`
	Grant         string    `json:"grant,omitempty"`
	GrantSet      string    `json:"grant_set,omitempty"`
	Access        string    `json:"access"`
	AccessExpires time.Time `json:"access_expires,omitzero"`
	Refresh       string    `json:"refresh,omitempty"`
}

func (c Credential) Fresh(now time.Time, margin time.Duration) bool {
	if c.Kind == KindKey {
		return c.Access != ""
	}
	return c.Access != "" && now.Add(margin).Before(c.AccessExpires)
}

var ErrNotFound = errors.New("no sign-in is stored")

type UnavailableError struct {
	Err error
}

func (e *UnavailableError) Error() string {
	return "the system keychain cannot be used: " + e.Err.Error()
}

func (e *UnavailableError) Unwrap() error { return e.Err }

type Store interface {
	Get(context string) (Credential, error)
	Set(context string, c Credential) error
	Delete(context string) error
}

func Open(dir string, ctx config.Context) Store {
	if ctx.Storage == config.StorageFile {
		return FileStore{Dir: filepath.Join(dir, "credentials")}
	}
	return Keychain{Dir: dir}
}

type Keychain struct {
	Dir string
}

func (k Keychain) account(name string) string {
	return filepath.Join(k.Dir, name)
}

func (k Keychain) Get(name string) (Credential, error) {
	raw, err := keyring.Get(service, k.account(name))
	if errors.Is(err, keyring.ErrNotFound) {
		return Credential{}, ErrNotFound
	}
	if err != nil {
		return Credential{}, &UnavailableError{Err: err}
	}
	return decode([]byte(raw))
}

func (k Keychain) Set(name string, c Credential) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	if err := keyring.Set(service, k.account(name), string(raw)); err != nil {
		return &UnavailableError{Err: err}
	}
	return nil
}

func (k Keychain) Delete(name string) error {
	err := keyring.Delete(service, k.account(name))
	if errors.Is(err, keyring.ErrNotFound) {
		return nil
	}
	if err != nil {
		return &UnavailableError{Err: err}
	}
	return nil
}

type FileStore struct {
	Dir string
}

func (s FileStore) path(name string) (string, error) {
	if err := config.ValidName(name); err != nil {
		return "", err
	}
	return filepath.Join(s.Dir, name+".json"), nil
}

func (s FileStore) Get(name string) (Credential, error) {
	p, err := s.path(name)
	if err != nil {
		return Credential{}, err
	}
	raw, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return Credential{}, ErrNotFound
	}
	if err != nil {
		return Credential{}, err
	}
	return decode(raw)
}

func (s FileStore) Set(name string, c Credential) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return config.WriteFile(p, raw)
}

func (s FileStore) Delete(name string) error {
	p, err := s.path(name)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func decode(raw []byte) (Credential, error) {
	var c Credential
	if err := json.Unmarshal(raw, &c); err != nil {
		return Credential{}, fmt.Errorf("the stored sign-in cannot be read: %w", err)
	}
	if c.Kind != KindOAuth && c.Kind != KindKey {
		return Credential{}, fmt.Errorf("the stored sign-in has an unknown kind %q", c.Kind)
	}
	return c, nil
}
