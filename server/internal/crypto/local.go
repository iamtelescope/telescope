package crypto

import (
	"context"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

const (
	ProviderLocal = "local"

	KeyLen      = 32
	keyIDPrefix = "local:"
	keyIDLen    = 16

	wrapFormatVersion = byte(1)
	wrapSaltLen       = 32
	wrapNonceLen      = 12
	wrapHeaderLen     = 1 + wrapSaltLen + wrapNonceLen
	wrapKDFInfo       = "telescope/local-key-wrapper/v1"
)

func Providers() []string {
	return []string{ProviderLocal}
}

type LocalKeyWrapper struct {
	key   []byte
	keyID string
}

func NewLocalKeyWrapper(encodedKey string) (*LocalKeyWrapper, error) {
	key, err := DecodeKey(encodedKey)
	if err != nil {
		return nil, err
	}
	return &LocalKeyWrapper{key: key, keyID: keyFingerprint(key)}, nil
}

func (l *LocalKeyWrapper) Name() string {
	return ProviderLocal
}

func (l *LocalKeyWrapper) KeyID() string {
	return l.keyID
}

func (l *LocalKeyWrapper) Wrap(ctx context.Context, dek []byte) ([]byte, string, error) {
	if len(dek) != dataKeyLen {
		return nil, "", fmt.Errorf("crypto: data key must be %d bytes", dataKeyLen)
	}
	salt := make([]byte, wrapSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, "", fmt.Errorf("crypto: could not generate a key wrapping salt: %w", err)
	}
	nonce := make([]byte, wrapNonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, "", fmt.Errorf("crypto: could not generate a key wrapping nonce: %w", err)
	}

	aead, err := l.subkeyAEAD(salt)
	if err != nil {
		return nil, "", err
	}

	header := make([]byte, 0, 1+wrapSaltLen)
	header = append(header, wrapFormatVersion)
	header = append(header, salt...)

	sealed := aead.Seal(nil, nonce, dek, header)

	wrapped := make([]byte, 0, wrapHeaderLen+len(sealed))
	wrapped = append(wrapped, header...)
	wrapped = append(wrapped, nonce...)
	wrapped = append(wrapped, sealed...)
	return wrapped, l.keyID, nil
}

func (l *LocalKeyWrapper) Unwrap(ctx context.Context, wrapped []byte, keyID string) ([]byte, error) {
	if subtle.ConstantTimeCompare([]byte(keyID), []byte(l.keyID)) != 1 {
		return nil, newDecryptError("crypto: record was encrypted with key %q but the configured encryption.local.key is %q (key mismatch)", keyID, l.keyID)
	}
	if len(wrapped) < wrapHeaderLen || wrapped[0] != wrapFormatVersion {
		return nil, ErrDecrypt
	}
	header := wrapped[:1+wrapSaltLen]
	salt := wrapped[1 : 1+wrapSaltLen]
	nonce := wrapped[1+wrapSaltLen : wrapHeaderLen]

	aead, err := l.subkeyAEAD(salt)
	if err != nil {
		return nil, err
	}
	dek, err := aead.Open(nil, nonce, wrapped[wrapHeaderLen:], header)
	if err != nil {
		return nil, ErrDecrypt
	}
	return dek, nil
}

func (l *LocalKeyWrapper) subkeyAEAD(salt []byte) (cipher.AEAD, error) {
	subkey, err := hkdf.Key(sha256.New, l.key, salt, wrapKDFInfo, KeyLen)
	if err != nil {
		return nil, fmt.Errorf("crypto: could not derive a key wrapping subkey: %w", err)
	}
	defer clear(subkey)
	return newAEAD(subkey)
}

func DecodeKey(encodedKey string) ([]byte, error) {
	trimmed := strings.TrimSpace(encodedKey)
	if trimmed == "" {
		return nil, errors.New("crypto: encryption key is empty")
	}
	raw, err := decodeBase64(trimmed)
	if err != nil {
		return nil, errors.New("crypto: encryption key is not valid base64")
	}
	if len(raw) != KeyLen {
		return nil, fmt.Errorf("crypto: encryption key decodes to %d bytes, expected exactly %d", len(raw), KeyLen)
	}
	return raw, nil
}

func GenerateKey() (string, error) {
	key := make([]byte, KeyLen)
	if _, err := rand.Read(key); err != nil {
		return "", fmt.Errorf("crypto: could not generate an encryption key: %w", err)
	}
	defer clear(key)
	return base64.StdEncoding.EncodeToString(key), nil
}

func decodeBase64(s string) ([]byte, error) {
	if raw, err := base64.StdEncoding.DecodeString(s); err == nil {
		return raw, nil
	}
	return base64.RawStdEncoding.DecodeString(s)
}

func keyFingerprint(key []byte) string {
	sum := sha256.Sum256(key)
	return keyIDPrefix + hex.EncodeToString(sum[:])[:keyIDLen]
}

func (l *LocalKeyWrapper) DeriveKey(purpose string) ([]byte, error) {
	if purpose == "" {
		return nil, errors.New("crypto: a derived key needs a purpose")
	}
	key, err := hkdf.Key(sha256.New, l.key, nil, "telescope/derived/"+purpose, KeyLen)
	if err != nil {
		return nil, fmt.Errorf("crypto: could not derive a %s key: %w", purpose, err)
	}
	return key, nil
}
