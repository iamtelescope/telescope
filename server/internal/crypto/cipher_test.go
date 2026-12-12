package crypto

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

var testAAD = []byte("connections:1:password")

func testKey(t *testing.T) string {
	t.Helper()
	key, err := GenerateKey()
	require.NoError(t, err)
	return key
}

func newTestCipher(t *testing.T, encodedKey string) *Cipher {
	t.Helper()
	wrapper, err := NewLocalKeyWrapper(encodedKey)
	require.NoError(t, err)
	c, err := NewCipher(wrapper)
	require.NoError(t, err)
	return c
}

type fakeWrapper struct {
	wrapCalls   int
	unwrapCalls int
}

func (f *fakeWrapper) Name() string { return "fake" }

func (f *fakeWrapper) Wrap(ctx context.Context, dek []byte) ([]byte, string, error) {
	f.wrapCalls++
	wrapped := make([]byte, len(dek))
	for i, b := range dek {
		wrapped[i] = b ^ 0xAA
	}
	return wrapped, "fake-key-1", nil
}

func (f *fakeWrapper) Unwrap(ctx context.Context, wrapped []byte, keyID string) ([]byte, error) {
	f.unwrapCalls++
	if keyID != "fake-key-1" {
		return nil, fmt.Errorf("crypto: key mismatch (%q)", keyID)
	}
	dek := make([]byte, len(wrapped))
	for i, b := range wrapped {
		dek[i] = b ^ 0xAA
	}
	return dek, nil
}

func TestCipher_RoundTrip(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	plaintext := []byte("super secret connection password")
	aad := []byte("connections:42")

	envelope, err := c.Encrypt(ctx, plaintext, aad)
	require.NoError(t, err)
	assert.Equal(t, EnvelopeVersion, envelope.Version)
	assert.Equal(t, ProviderLocal, envelope.Provider)
	assert.NotEmpty(t, envelope.KeyID)
	assert.NotEmpty(t, envelope.Nonce)
	assert.NotContains(t, string(envelope.Ciphertext), "super secret")

	got, err := c.Decrypt(ctx, envelope, aad)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)
}

func TestCipher_RoundTripEmptyPlaintext(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	aad := []byte("connections:empty")
	envelope, err := c.Encrypt(ctx, nil, aad)
	require.NoError(t, err)

	got, err := c.Decrypt(ctx, envelope, aad)
	require.NoError(t, err)
	assert.Empty(t, got)
}

func TestCipher_EmptyAADIsRejected(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	for _, aad := range [][]byte{nil, {}} {
		_, err := c.Encrypt(ctx, []byte("payload"), aad)
		require.Error(t, err)
		assert.ErrorIs(t, err, ErrAADRequired)
	}

	envelope, err := c.Encrypt(ctx, []byte("payload"), []byte("connections:1"))
	require.NoError(t, err)

	for _, aad := range [][]byte{nil, {}} {
		got, err := c.Decrypt(ctx, envelope, aad)
		require.Error(t, err)
		assert.Nil(t, got)
		assert.ErrorIs(t, err, ErrAADRequired)
	}
}

func TestCipher_EnvelopeCannotBeRelocatedToAnotherAAD(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	rowA := []byte("connections:1:password")
	rowB := []byte("connections:2:password")

	envelope, err := c.Encrypt(ctx, []byte("row one password"), rowA)
	require.NoError(t, err)

	got, err := c.Decrypt(ctx, envelope, rowB)
	require.Error(t, err)
	assert.Nil(t, got)
	assert.ErrorIs(t, err, ErrDecrypt)

	got, err = c.Decrypt(ctx, envelope, rowA)
	require.NoError(t, err)
	assert.Equal(t, []byte("row one password"), got)
}

func TestCipher_EnvelopeHeaderIsAuthenticated(t *testing.T) {
	ctx := context.Background()
	c, err := NewCipher(laxWrapper{})
	require.NoError(t, err)
	aad := []byte("connections:1")

	envelope, err := c.Encrypt(ctx, []byte("payload"), aad)
	require.NoError(t, err)

	tampered := *envelope
	tampered.KeyID = envelope.KeyID + "x"
	_, err = c.Decrypt(ctx, &tampered, aad)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)

	got, err := c.Decrypt(ctx, envelope, aad)
	require.NoError(t, err)
	assert.Equal(t, []byte("payload"), got)
}

type laxWrapper struct{}

func (laxWrapper) Name() string { return "lax" }

func (laxWrapper) Wrap(ctx context.Context, dek []byte) ([]byte, string, error) {
	wrapped := make([]byte, len(dek))
	for i, b := range dek {
		wrapped[i] = b ^ 0x5A
	}
	return wrapped, "lax-key-1", nil
}

func (laxWrapper) Unwrap(ctx context.Context, wrapped []byte, keyID string) ([]byte, error) {
	dek := make([]byte, len(wrapped))
	for i, b := range wrapped {
		dek[i] = b ^ 0x5A
	}
	return dek, nil
}

func TestCipher_EveryEncryptUsesAFreshDataKey(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	aad := []byte("connections:1")
	first, err := c.Encrypt(ctx, []byte("same plaintext"), aad)
	require.NoError(t, err)
	second, err := c.Encrypt(ctx, []byte("same plaintext"), aad)
	require.NoError(t, err)

	assert.NotEqual(t, first.WrappedDEK, second.WrappedDEK)
	assert.NotEqual(t, first.Nonce, second.Nonce)
	assert.NotEqual(t, first.Ciphertext, second.Ciphertext)
	assert.Equal(t, first.KeyID, second.KeyID)
}

func TestCipher_AADMismatchFails(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	plaintext := []byte("bound to row A")
	envelope, err := c.Encrypt(ctx, plaintext, []byte("connections:A"))
	require.NoError(t, err)

	got, err := c.Decrypt(ctx, envelope, []byte("connections:B"))
	require.Error(t, err)
	assert.Nil(t, got)
	assert.ErrorIs(t, err, ErrDecrypt)
	assert.NotContains(t, err.Error(), "bound to row A")
}

func TestCipher_WrongKeyIdentifiesMismatch(t *testing.T) {
	ctx := context.Background()
	first := newTestCipher(t, testKey(t))
	second := newTestCipher(t, testKey(t))

	envelope, err := first.Encrypt(ctx, []byte("payload"), testAAD)
	require.NoError(t, err)

	_, err = second.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
	assert.Equal(t, ErrDecrypt.Error(), err.Error())
	assert.NotContains(t, err.Error(), envelope.KeyID)
	assert.NotContains(t, err.Error(), base64.StdEncoding.EncodeToString(envelope.Ciphertext))
	assert.NotContains(t, err.Error(), string(envelope.Ciphertext))

	var detailed *DecryptError
	require.ErrorAs(t, err, &detailed)
	assert.Contains(t, detailed.Detail(), "key mismatch")
	assert.Contains(t, detailed.Detail(), envelope.KeyID)
}

func TestCipher_EmptyKeyIDIsAMismatch(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("payload"), testAAD)
	require.NoError(t, err)
	envelope.KeyID = ""

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)

	var detailed *DecryptError
	require.ErrorAs(t, err, &detailed)
	assert.Contains(t, detailed.Detail(), "key mismatch")
}

func TestCipher_TamperedCiphertextFails(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("do not modify me"), testAAD)
	require.NoError(t, err)
	envelope.Ciphertext[0] ^= 0x01

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
	assert.NotContains(t, err.Error(), "do not modify me")
}

func TestCipher_TamperedNonceFails(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("do not modify me"), testAAD)
	require.NoError(t, err)
	envelope.Nonce[0] ^= 0x01

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestCipher_TamperedWrappedDEKFails(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("do not modify me"), testAAD)
	require.NoError(t, err)
	envelope.WrappedDEK[len(envelope.WrappedDEK)-1] ^= 0x01

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestCipher_TruncatedWrappedDEKFails(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("payload"), testAAD)
	require.NoError(t, err)
	envelope.WrappedDEK = envelope.WrappedDEK[:4]

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestCipher_LargePayload(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	plaintext := make([]byte, 1<<20)
	_, err := rand.Read(plaintext)
	require.NoError(t, err)

	aad := []byte("connections:big")
	envelope, err := c.Encrypt(ctx, plaintext, aad)
	require.NoError(t, err)
	assert.Len(t, envelope.WrappedDEK, wrapHeaderLen+dataKeyLen+16)

	got, err := c.Decrypt(ctx, envelope, aad)
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)
}

func TestCipher_SubstitutableKeyWrapper(t *testing.T) {
	ctx := context.Background()
	wrapper := &fakeWrapper{}
	c, err := NewCipher(wrapper)
	require.NoError(t, err)

	plaintext := []byte("wrapper seam is pluggable")
	envelope, err := c.Encrypt(ctx, plaintext, []byte("aad"))
	require.NoError(t, err)
	assert.Equal(t, "fake", envelope.Provider)
	assert.Equal(t, "fake-key-1", envelope.KeyID)
	assert.Equal(t, 1, wrapper.wrapCalls)

	got, err := c.Decrypt(ctx, envelope, []byte("aad"))
	require.NoError(t, err)
	assert.Equal(t, plaintext, got)
	assert.Equal(t, 1, wrapper.unwrapCalls)

	require.NoError(t, Canary(ctx, c))
}

func TestCipher_RejectsForeignProviderEnvelope(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("payload"), testAAD)
	require.NoError(t, err)
	envelope.Provider = "aws_kms"

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
	assert.Equal(t, ErrDecrypt.Error(), err.Error())
	assert.NotContains(t, err.Error(), "aws_kms")

	var detailed *DecryptError
	require.ErrorAs(t, err, &detailed)
	assert.Contains(t, detailed.Detail(), "aws_kms")
	assert.Contains(t, detailed.Detail(), ProviderLocal)
}

func TestCipher_RejectsUnknownEnvelopeVersion(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("payload"), testAAD)
	require.NoError(t, err)
	envelope.Version = EnvelopeVersion + 1

	_, err = c.Decrypt(ctx, envelope, testAAD)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "envelope version")
}

func TestNewCipher_RequiresWrapper(t *testing.T) {
	_, err := NewCipher(nil)
	require.Error(t, err)
}

func TestCipher_ZeroValueDoesNotPanic(t *testing.T) {
	ctx := context.Background()

	for name, c := range map[string]*Cipher{"zero value": {}, "nil": nil} {
		t.Run(name, func(t *testing.T) {
			provider, err := c.Provider()
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrNoWrapper)
			assert.Empty(t, provider)

			_, err = c.Encrypt(ctx, []byte("payload"), testAAD)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrNoWrapper)

			_, err = c.Decrypt(ctx, &Envelope{}, testAAD)
			require.Error(t, err)
			assert.ErrorIs(t, err, ErrNoWrapper)
		})
	}
}

func TestLocalKeyWrapper_WrapIsSaltedPerCall(t *testing.T) {
	ctx := context.Background()
	wrapper, err := NewLocalKeyWrapper(testKey(t))
	require.NoError(t, err)

	dek := make([]byte, dataKeyLen)
	_, err = rand.Read(dek)
	require.NoError(t, err)

	first, firstKeyID, err := wrapper.Wrap(ctx, dek)
	require.NoError(t, err)
	second, secondKeyID, err := wrapper.Wrap(ctx, dek)
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
	assert.NotEqual(t, first[1:1+wrapSaltLen], second[1:1+wrapSaltLen])
	assert.Equal(t, firstKeyID, secondKeyID)

	firstDEK, err := wrapper.Unwrap(ctx, first, firstKeyID)
	require.NoError(t, err)
	secondDEK, err := wrapper.Unwrap(ctx, second, secondKeyID)
	require.NoError(t, err)
	assert.Equal(t, dek, firstDEK)
	assert.Equal(t, dek, secondDEK)
}

func TestLocalKeyWrapper_TamperedSaltFails(t *testing.T) {
	ctx := context.Background()
	wrapper, err := NewLocalKeyWrapper(testKey(t))
	require.NoError(t, err)

	dek := make([]byte, dataKeyLen)
	_, err = rand.Read(dek)
	require.NoError(t, err)

	wrapped, keyID, err := wrapper.Wrap(ctx, dek)
	require.NoError(t, err)
	wrapped[1] ^= 0x01

	_, err = wrapper.Unwrap(ctx, wrapped, keyID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestLocalKeyWrapper_UnknownWrapFormatRejected(t *testing.T) {
	ctx := context.Background()
	wrapper, err := NewLocalKeyWrapper(testKey(t))
	require.NoError(t, err)

	dek := make([]byte, dataKeyLen)
	wrapped, keyID, err := wrapper.Wrap(ctx, dek)
	require.NoError(t, err)
	wrapped[0] = 0xFF

	_, err = wrapper.Unwrap(ctx, wrapped, keyID)
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrDecrypt)
}

func TestCanary_DetectsBrokenWrapper(t *testing.T) {
	c, err := NewCipher(&brokenWrapper{})
	require.NoError(t, err)
	require.Error(t, Canary(context.Background(), c))
}

type brokenWrapper struct{}

func (b *brokenWrapper) Name() string { return "broken" }

func (b *brokenWrapper) Wrap(ctx context.Context, dek []byte) ([]byte, string, error) {
	return []byte("nonsense"), "broken-key", nil
}

func (b *brokenWrapper) Unwrap(ctx context.Context, wrapped []byte, keyID string) ([]byte, error) {
	return nil, ErrDecrypt
}

func TestEnvelope_IsSelfDescribing(t *testing.T) {
	ctx := context.Background()
	c := newTestCipher(t, testKey(t))

	envelope, err := c.Encrypt(ctx, []byte("payload"), []byte("aad"))
	require.NoError(t, err)

	raw, err := envelope.Marshal()
	require.NoError(t, err)

	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields))
	assert.Equal(t, float64(EnvelopeVersion), fields["v"])
	assert.Equal(t, ProviderLocal, fields["provider"])
	assert.Equal(t, envelope.KeyID, fields["key_id"])
	assert.Contains(t, fields, "wrapped_dek")
	assert.Contains(t, fields, "nonce")
	assert.Contains(t, fields, "ciphertext")

	parsed, err := ParseEnvelope(raw)
	require.NoError(t, err)
	assert.Equal(t, envelope, parsed)

	got, err := c.Decrypt(ctx, parsed, []byte("aad"))
	require.NoError(t, err)
	assert.Equal(t, []byte("payload"), got)
}

func TestParseEnvelope_Malformed(t *testing.T) {
	_, err := ParseEnvelope([]byte("{not json"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "malformed envelope")
}

func TestParseEnvelope_RejectsNull(t *testing.T) {
	for _, raw := range []string{"null", " null\n"} {
		parsed, err := ParseEnvelope([]byte(raw))
		require.Error(t, err)
		assert.Nil(t, parsed)
		assert.Contains(t, err.Error(), "malformed envelope")
	}
}

func TestNewLocalKeyWrapper_RejectsBadKeys(t *testing.T) {
	cases := []struct {
		name string
		key  string
		want string
	}{
		{"empty", "", "empty"},
		{"whitespace only", "   ", "empty"},
		{"not base64", "not base64 at all!!", "valid base64"},
		{"too short", base64.StdEncoding.EncodeToString(make([]byte, 16)), "expected exactly 32"},
		{"too long", base64.StdEncoding.EncodeToString(make([]byte, 64)), "expected exactly 32"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewLocalKeyWrapper(tc.key)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestNewLocalKeyWrapper_AcceptsPaddedAndUnpaddedAndSurroundingWhitespace(t *testing.T) {
	raw := make([]byte, KeyLen)
	_, err := rand.Read(raw)
	require.NoError(t, err)

	padded, err := NewLocalKeyWrapper(base64.StdEncoding.EncodeToString(raw))
	require.NoError(t, err)
	unpadded, err := NewLocalKeyWrapper(base64.RawStdEncoding.EncodeToString(raw))
	require.NoError(t, err)
	spaced, err := NewLocalKeyWrapper("\n  " + base64.StdEncoding.EncodeToString(raw) + "  \n")
	require.NoError(t, err)

	assert.Equal(t, padded.KeyID(), unpadded.KeyID())
	assert.Equal(t, padded.KeyID(), spaced.KeyID())
}

func TestGenerateKey_Is32BytesOfBase64(t *testing.T) {
	seen := make(map[string]struct{}, 8)
	for i := 0; i < 8; i++ {
		key, err := GenerateKey()
		require.NoError(t, err)
		raw, err := base64.StdEncoding.DecodeString(key)
		require.NoError(t, err)
		assert.Len(t, raw, KeyLen)
		assert.NotContains(t, key, "\n")
		_, dup := seen[key]
		assert.False(t, dup, "generated key must not repeat")
		seen[key] = struct{}{}
	}
}

func TestKeyID_DoesNotLeakKeyMaterial(t *testing.T) {
	key := testKey(t)
	wrapper, err := NewLocalKeyWrapper(key)
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(wrapper.KeyID(), keyIDPrefix))
	assert.NotContains(t, wrapper.KeyID(), key)
	assert.NotContains(t, key, strings.TrimPrefix(wrapper.KeyID(), keyIDPrefix))
}

func TestSecret_Redacts(t *testing.T) {
	secret := NewSecretString("hunter2-the-real-password")

	assert.Equal(t, "hunter2-the-real-password", secret.RevealString())
	assert.Equal(t, []byte("hunter2-the-real-password"), secret.Reveal())
	assert.Equal(t, 25, secret.Len())
	assert.False(t, secret.IsEmpty())

	assert.NotContains(t, fmt.Sprintf("%v", secret), "hunter2")
	assert.NotContains(t, fmt.Sprintf("%s", secret), "hunter2")
	assert.NotContains(t, fmt.Sprintf("%#v", secret), "hunter2")
	assert.NotContains(t, fmt.Sprintf("%+v", secret), "hunter2")
	assert.NotContains(t, secret.String(), "hunter2")
	assert.NotContains(t, secret.GoString(), "hunter2")

	encoded, err := json.Marshal(secret)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "hunter2")

	wrapped, err := json.Marshal(struct {
		Password Secret `json:"password"`
	}{Password: secret})
	require.NoError(t, err)
	assert.NotContains(t, string(wrapped), "hunter2")

	buf := &strings.Builder{}
	logger := slog.New(slog.NewJSONHandler(buf, nil))
	logger.Info("connection", slog.Any("password", secret))
	logger.Info("connection", "password", secret)
	assert.NotContains(t, buf.String(), "hunter2")
	assert.Contains(t, buf.String(), redactedPlaceholder)
}

func TestSecret_UnmarshalJSON(t *testing.T) {
	var secret Secret
	require.NoError(t, json.Unmarshal([]byte(`"hunter2-the-real-password"`), &secret))
	assert.Equal(t, "hunter2-the-real-password", secret.RevealString())

	var dto struct {
		Password Secret `json:"password"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"password":"s3kr3t"}`), &dto))
	assert.Equal(t, "s3kr3t", dto.Password.RevealString())
	assert.Equal(t, 6, dto.Password.Len())

	encoded, err := json.Marshal(dto)
	require.NoError(t, err)
	assert.NotContains(t, string(encoded), "s3kr3t")

	var nullable struct {
		Password Secret `json:"password"`
	}
	require.NoError(t, json.Unmarshal([]byte(`{"password":null}`), &nullable))
	assert.True(t, nullable.Password.IsEmpty())

	var wrongType Secret
	require.Error(t, json.Unmarshal([]byte(`{"nope":1}`), &wrongType))
}

func TestSecret_UnmarshalYAML(t *testing.T) {
	var dto struct {
		Password Secret `yaml:"password"`
	}
	require.NoError(t, yaml.Unmarshal([]byte("password: s3kr3t\n"), &dto))
	assert.Equal(t, "s3kr3t", dto.Password.RevealString())

	var empty struct {
		Password Secret `yaml:"password"`
	}
	require.NoError(t, yaml.Unmarshal([]byte("password:\n"), &empty))
	assert.True(t, empty.Password.IsEmpty())

	var wrongType struct {
		Password Secret `yaml:"password"`
	}
	require.Error(t, yaml.Unmarshal([]byte("password:\n  a: 1\n"), &wrongType))
}

func TestSecret_ZeroValue(t *testing.T) {
	var secret Secret
	assert.True(t, secret.IsEmpty())
	assert.Equal(t, 0, secret.Len())
	assert.Empty(t, secret.Reveal())
	assert.Equal(t, redactedPlaceholder, secret.String())
}

func TestDeriveKey_StablePerKeyAndPurpose(t *testing.T) {
	encoded := testKey(t)
	a, err := NewLocalKeyWrapper(encoded)
	require.NoError(t, err)
	again, err := NewLocalKeyWrapper(encoded)
	require.NoError(t, err)
	other, err := NewLocalKeyWrapper(testKey(t))
	require.NoError(t, err)
	c, err := NewCipher(a)
	require.NoError(t, err)

	first, err := c.DeriveKey("login-limiter")
	require.NoError(t, err)
	same, err := again.DeriveKey("login-limiter")
	require.NoError(t, err)
	elsewhere, err := a.DeriveKey("something-else")
	require.NoError(t, err)
	foreign, err := other.DeriveKey("login-limiter")
	require.NoError(t, err)

	assert.Len(t, first, KeyLen)
	assert.Equal(t, first, same, "every replica with the key derives the same one")
	assert.NotEqual(t, first, elsewhere, "each purpose gets its own key")
	assert.NotEqual(t, first, foreign)
	_, err = a.DeriveKey("")
	assert.Error(t, err)
}
