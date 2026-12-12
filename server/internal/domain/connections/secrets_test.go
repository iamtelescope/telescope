package connections

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/store"
)

func testSecrets(t *testing.T, seed byte) *Secrets {
	t.Helper()
	key := make([]byte, crypto.KeyLen)
	for i := range key {
		key[i] = seed + byte(i)
	}
	wrapper, err := crypto.NewLocalKeyWrapper(base64.StdEncoding.EncodeToString(key))
	require.NoError(t, err)
	cipher, err := crypto.NewCipher(wrapper)
	require.NoError(t, err)
	return NewSecrets(cipher)
}

func TestSecrets_RoundTrip(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)

	sealed, err := s.seal(ctx, 42, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)
	require.NotEmpty(t, sealed)
	assert.NotContains(t, string(sealed), "hunter2",
		"the stored column must never contain the plaintext")

	bag, err := s.open(ctx, store.Connection{ID: 42, Kind: "clickhouse", Secrets: sealed})
	require.NoError(t, err)
	assert.Equal(t, secretBag{"password": "hunter2"}, bag)
}

func TestSecrets_EmptyBagStoresNothing(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)

	sealed, err := s.seal(ctx, 1, "docker", secretBag{})
	require.NoError(t, err)
	assert.Nil(t, sealed, "an empty bag leaves the secrets column NULL")

	bag, err := s.open(ctx, store.Connection{ID: 1, Kind: "docker"})
	require.NoError(t, err)
	assert.Empty(t, bag)
}

func TestSecrets_AADBindsIDAndKind(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)

	sealed, err := s.seal(ctx, 42, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	_, err = s.open(ctx, store.Connection{ID: 43, Kind: "clickhouse", Secrets: sealed})
	assert.ErrorIs(t, err, ErrSecretsUnavailable, "a moved row must not decrypt")

	_, err = s.open(ctx, store.Connection{ID: 42, Kind: "starrocks", Secrets: sealed})
	assert.ErrorIs(t, err, ErrSecretsUnavailable, "a retyped row must not decrypt")
}

func TestSecrets_ForeignKeyIsUndecryptable(t *testing.T) {
	ctx := context.Background()
	sealed, err := testSecrets(t, 1).seal(ctx, 42, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	_, err = testSecrets(t, 9).open(ctx, store.Connection{ID: 42, Kind: "clickhouse", Secrets: sealed})
	require.ErrorIs(t, err, ErrSecretsUnavailable)
	assert.NotContains(t, err.Error(), "hunter2")
}

func TestSecrets_StoredKeysReadableWithoutDecrypting(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)
	sealed, err := s.seal(ctx, 7, "clickhouse", secretBag{"password": "p", "client_cert_key": "k"})
	require.NoError(t, err)

	keys, err := storedSecretKeys(sealed)
	require.NoError(t, err)
	assert.Equal(t, []string{"client_cert_key", "password"}, keys)

	keys, err = storedSecretKeys(nil)
	require.NoError(t, err)
	assert.Nil(t, keys)
}

func TestSecrets_UnparseableColumnIsNotReportedAsAbsent(t *testing.T) {
	keys, err := storedSecretKeys([]byte("not json"))
	require.ErrorIs(t, err, ErrSecretsUnavailable,
		"a column that cannot be parsed must not read back as 'no secrets stored'")
	assert.Nil(t, keys)
}

func TestSecrets_UnreadablePresenceMap(t *testing.T) {
	pm := unreadablePresenceMap("clickhouse")
	assert.Equal(t, PresenceMap{
		"password":        {Set: false, Unreadable: true},
		"client_cert_key": {Set: false, Unreadable: true},
	}, pm)
}

func TestSecrets_AADCoversPresenceKeys(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)
	sealed, err := s.seal(ctx, 7, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	var column secretsColumn
	require.NoError(t, json.Unmarshal(sealed, &column))
	tampered, err := json.Marshal(secretsColumn{
		Keys:     []string{"password", "client_cert_key"},
		Envelope: column.Envelope,
	})
	require.NoError(t, err)

	_, err = s.open(ctx, store.Connection{ID: 7, Kind: "clickhouse", Secrets: tampered})
	assert.ErrorIs(t, err, ErrSecretsUnavailable,
		"flipping the presence map without touching the ciphertext must be detected")
}

func TestPatchCoversEverySecret(t *testing.T) {
	full := SecretInput{"password": secret("p"), "client_cert_key": secret("k")}
	assert.True(t, patchCoversEverySecret("clickhouse", nil, full))

	partial := SecretInput{"password": secret("p")}
	assert.False(t, patchCoversEverySecret("clickhouse", nil, partial))

	cleared := SecretInput{"password": secret("p"), "client_cert_key": nil}
	assert.False(t, patchCoversEverySecret("clickhouse", nil, cleared),
		"clearing a key is not the same as supplying it")

	assert.True(t, patchCoversEverySecret("docker", nil, SecretInput{}),
		"a kind with no secret keys never needs the stored bag")
	assert.False(t, patchCoversEverySecret("redis", nil, SecretInput{}))

	token := SecretInput{"token": secret("t")}
	assert.False(t, patchCoversEverySecret("kubernetes", credentialsData(), token),
		"a token alone leaves the client key to the stored bag")
	assert.True(t, patchCoversEverySecret("kubernetes", kubeconfigData(""), SecretInput{"kubeconfig": secret("k")}),
		"a kubeconfig connection needs only the kubeconfig")
}

func TestSecrets_ResolveMergesIntoData(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)
	sealed, err := s.seal(ctx, 7, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	merged, err := s.ResolveSecrets(ctx, store.Connection{
		ID:      7,
		Kind:    "clickhouse",
		Data:    json.RawMessage(`{"host":"ch","port":8443,"user":"default"}`),
		Secrets: sealed,
	})
	require.NoError(t, err)

	var out map[string]any
	require.NoError(t, json.Unmarshal(merged, &out))
	assert.Equal(t, "hunter2", out["password"])
	assert.Equal(t, "ch", out["host"])
}

func TestSecrets_ResolveWithoutSecrets(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)

	merged, err := s.ResolveSecrets(ctx, store.Connection{
		ID: 7, Kind: "docker", Data: json.RawMessage(`{"address":"unix:///x"}`),
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"address":"unix:///x"}`, string(merged))

	merged, err = s.ResolveSecrets(ctx, store.Connection{ID: 7, Kind: "docker"})
	require.NoError(t, err)
	assert.JSONEq(t, `{}`, string(merged))
}

func TestSecrets_MalformedColumn(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)

	_, err := s.open(ctx, store.Connection{ID: 1, Kind: "docker", Secrets: []byte("{")})
	assert.ErrorIs(t, err, ErrSecretsUnavailable)

	_, err = s.open(ctx, store.Connection{ID: 1, Kind: "docker", Secrets: []byte(`{"keys":[],"envelope":{}}`)})
	assert.ErrorIs(t, err, ErrSecretsUnavailable)
}

func TestSecrets_LargeValueRoundTrips(t *testing.T) {
	ctx := context.Background()
	s := testSecrets(t, 1)
	kubeconfig := strings.Repeat("y", 256*1024)

	sealed, err := s.seal(ctx, 3, "kubernetes", secretBag{"kubeconfig": kubeconfig})
	require.NoError(t, err)
	bag, err := s.open(ctx, store.Connection{ID: 3, Kind: "kubernetes", Secrets: sealed})
	require.NoError(t, err)
	assert.Equal(t, kubeconfig, bag["kubeconfig"])
}

func TestSecrets_RewrapMovesRowToTheNewKey(t *testing.T) {
	ctx := context.Background()
	oldSecrets := testSecrets(t, 1)
	newSecrets := testSecrets(t, 9)

	sealed, err := oldSecrets.seal(ctx, 42, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)
	conn := store.Connection{ID: 42, Kind: "clickhouse", Secrets: sealed}

	_, err = newSecrets.open(ctx, conn)
	require.Error(t, err, "the new key must not read the old ciphertext before rotation")

	column, changed, err := newSecrets.Rewrap(ctx, conn, oldSecrets)
	require.NoError(t, err)
	require.True(t, changed)
	assert.NotEqual(t, sealed, column)
	assert.NotContains(t, string(column), "hunter2")

	rotated := store.Connection{ID: 42, Kind: "clickhouse", Secrets: column}
	bag, err := newSecrets.open(ctx, rotated)
	require.NoError(t, err)
	assert.Equal(t, secretBag{"password": "hunter2"}, bag)

	_, err = oldSecrets.open(ctx, rotated)
	assert.Error(t, err, "the old key must not read the rotated ciphertext")
}

func TestSecrets_RewrapIsIdempotent(t *testing.T) {
	ctx := context.Background()
	oldSecrets := testSecrets(t, 1)
	newSecrets := testSecrets(t, 9)

	sealed, err := oldSecrets.seal(ctx, 7, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	column, changed, err := newSecrets.Rewrap(ctx, store.Connection{ID: 7, Kind: "clickhouse", Secrets: sealed}, oldSecrets)
	require.NoError(t, err)
	require.True(t, changed)

	_, changed, err = newSecrets.Rewrap(ctx, store.Connection{ID: 7, Kind: "clickhouse", Secrets: column}, oldSecrets)
	require.NoError(t, err)
	assert.False(t, changed, "a row already on the new key must be skipped, so re-running is safe")
}

func TestSecrets_RewrapReportsRowsReadableByNeitherKey(t *testing.T) {
	ctx := context.Background()
	oldSecrets := testSecrets(t, 1)
	newSecrets := testSecrets(t, 9)
	strangerSecrets := testSecrets(t, 200)

	sealed, err := strangerSecrets.seal(ctx, 5, "clickhouse", secretBag{"password": "hunter2"})
	require.NoError(t, err)

	_, changed, err := newSecrets.Rewrap(ctx, store.Connection{ID: 5, Kind: "clickhouse", Secrets: sealed}, oldSecrets)
	require.Error(t, err)
	assert.False(t, changed)
	assert.ErrorIs(t, err, ErrSecretsUnavailable)
}

func TestSecrets_RewrapSkipsRowsWithoutSecrets(t *testing.T) {
	ctx := context.Background()
	column, changed, err := testSecrets(t, 9).Rewrap(ctx, store.Connection{ID: 3, Kind: "docker"}, testSecrets(t, 1))
	require.NoError(t, err)
	assert.False(t, changed)
	assert.Nil(t, column)
}
