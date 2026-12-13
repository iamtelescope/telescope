package testutil

import (
	"encoding/base64"
	"testing"

	"github.com/iamtelescope/telescope/internal/crypto"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
)

func TestEncryptionKey() string {
	key := make([]byte, crypto.KeyLen)
	for i := range key {
		key[i] = byte(i + 1)
	}
	return base64.StdEncoding.EncodeToString(key)
}

func NewCipher(t testing.TB) *crypto.Cipher {
	t.Helper()
	wrapper, err := crypto.NewLocalKeyWrapper(TestEncryptionKey())
	if err != nil {
		t.Fatalf("testutil: local key wrapper: %v", err)
	}
	c, err := crypto.NewCipher(wrapper)
	if err != nil {
		t.Fatalf("testutil: new cipher: %v", err)
	}
	return c
}

func NewSecrets(t testing.TB) *connsdomain.Secrets {
	t.Helper()
	return connsdomain.NewSecrets(NewCipher(t))
}
