package crypto

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
)

const dataKeyLen = 32

var (
	ErrDecrypt     = errors.New("crypto: decryption failed")
	ErrAADRequired = errors.New("crypto: additional authenticated data is required")
	ErrNoWrapper   = errors.New("crypto: cipher has no key wrapper")
)

type DecryptError struct {
	detail string
}

func (e *DecryptError) Error() string {
	return ErrDecrypt.Error()
}

func (e *DecryptError) Detail() string {
	return e.detail
}

func (e *DecryptError) Unwrap() error {
	return ErrDecrypt
}

func newDecryptError(format string, args ...any) *DecryptError {
	return &DecryptError{detail: fmt.Sprintf(format, args...)}
}

type KeyWrapper interface {
	Name() string
	Wrap(ctx context.Context, dek []byte) (wrapped []byte, keyID string, err error)
	Unwrap(ctx context.Context, wrapped []byte, keyID string) (dek []byte, err error)
}

type Cipher struct {
	wrapper KeyWrapper
}

func NewCipher(wrapper KeyWrapper) (*Cipher, error) {
	if wrapper == nil {
		return nil, errors.New("crypto: key wrapper is required")
	}
	return &Cipher{wrapper: wrapper}, nil
}

func (c *Cipher) Provider() (string, error) {
	if c == nil || c.wrapper == nil {
		return "", ErrNoWrapper
	}
	return c.wrapper.Name(), nil
}

func (c *Cipher) Encrypt(ctx context.Context, plaintext []byte, aad []byte) (*Envelope, error) {
	if c == nil || c.wrapper == nil {
		return nil, ErrNoWrapper
	}
	if len(aad) == 0 {
		return nil, ErrAADRequired
	}

	dek := make([]byte, dataKeyLen)
	if _, err := rand.Read(dek); err != nil {
		return nil, fmt.Errorf("crypto: could not generate a data key: %w", err)
	}
	defer clear(dek)

	wrapped, keyID, err := c.wrapper.Wrap(ctx, dek)
	if err != nil {
		return nil, err
	}

	aead, err := newAEAD(dek)
	if err != nil {
		return nil, err
	}

	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("crypto: could not generate a nonce: %w", err)
	}

	provider := c.wrapper.Name()
	bound := bindAAD(EnvelopeVersion, provider, keyID, aad)
	ciphertext := aead.Seal(nil, nonce, plaintext, bound)

	return &Envelope{
		Version:    EnvelopeVersion,
		Provider:   provider,
		KeyID:      keyID,
		WrappedDEK: wrapped,
		Nonce:      nonce,
		Ciphertext: ciphertext,
	}, nil
}

func (c *Cipher) Decrypt(ctx context.Context, envelope *Envelope, aad []byte) ([]byte, error) {
	if c == nil || c.wrapper == nil {
		return nil, ErrNoWrapper
	}
	if envelope == nil {
		return nil, errors.New("crypto: envelope is required")
	}
	if len(aad) == 0 {
		return nil, ErrAADRequired
	}
	if envelope.Version != EnvelopeVersion {
		return nil, fmt.Errorf("crypto: unsupported envelope version %d (this build understands version %d)", envelope.Version, EnvelopeVersion)
	}
	if envelope.Provider != c.wrapper.Name() {
		return nil, newDecryptError("crypto: envelope was wrapped by provider %q but the server is configured with provider %q", envelope.Provider, c.wrapper.Name())
	}

	dek, err := c.wrapper.Unwrap(ctx, envelope.WrappedDEK, envelope.KeyID)
	if err != nil {
		return nil, err
	}

	aead, err := newAEAD(dek)
	if err != nil {
		return nil, err
	}
	if len(envelope.Nonce) != aead.NonceSize() {
		return nil, ErrDecrypt
	}

	bound := bindAAD(envelope.Version, envelope.Provider, envelope.KeyID, aad)
	plaintext, err := aead.Open(nil, envelope.Nonce, envelope.Ciphertext, bound)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func bindAAD(version int, provider string, keyID string, aad []byte) []byte {
	buf := make([]byte, 0, 16+len(provider)+len(keyID)+len(aad))
	buf = binary.BigEndian.AppendUint32(buf, uint32(version))
	buf = appendLengthPrefixed(buf, []byte(provider))
	buf = appendLengthPrefixed(buf, []byte(keyID))
	buf = appendLengthPrefixed(buf, aad)
	return buf
}

func appendLengthPrefixed(dst []byte, field []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(field)))
	return append(dst, field...)
}

func Canary(ctx context.Context, c *Cipher) error {
	plaintext := []byte("telescope encryption canary")
	aad := []byte("telescope/encryption/canary")

	envelope, err := c.Encrypt(ctx, plaintext, aad)
	if err != nil {
		return fmt.Errorf("crypto: encryption canary failed to encrypt: %w", err)
	}
	got, err := c.Decrypt(ctx, envelope, aad)
	if err != nil {
		return fmt.Errorf("crypto: encryption canary failed to decrypt: %w", err)
	}
	if !bytes.Equal(got, plaintext) {
		return errors.New("crypto: encryption canary round trip returned different bytes")
	}
	return nil
}

func newAEAD(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("crypto: could not initialise the AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("crypto: could not initialise AES-GCM: %w", err)
	}
	return aead, nil
}

type keyDeriver interface {
	DeriveKey(purpose string) ([]byte, error)
}

func (c *Cipher) DeriveKey(purpose string) ([]byte, error) {
	d, ok := c.wrapper.(keyDeriver)
	if !ok {
		return nil, fmt.Errorf("crypto: the %s provider cannot derive keys", c.wrapper.Name())
	}
	return d.DeriveKey(purpose)
}
