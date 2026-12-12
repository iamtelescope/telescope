package connections

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/store"
)

func storedConn() (store.Connection, Data) {
	ssl := true
	return store.Connection{Kind: "clickhouse", Slug: "prod", Name: "Prod", Description: "old"},
		&ClickhouseData{Host: "ch", Port: 9000, User: "u", SSL: &ssl}
}

func TestApplyPatch_TakesOnlyTheMaskedFields(t *testing.T) {
	row, data := storedConn()
	pw := crypto.NewSecretString("s3cret")
	in := Input{Kind: "clickhouse", Name: "New", Description: "stale",
		Data:    &ClickhouseData{Host: "ch2", Port: 1, User: "stale"},
		Secrets: SecretInput{"password": &pw, "client_cert_key": &pw}}
	out, errs := applyPatch(row, data, in, patch.Of("name", "data.host", "secrets.password"))
	require.Empty(t, errs)
	assert.Equal(t, "New", out.Name)
	assert.Equal(t, "old", out.Description, "outside the mask: the stored value, not the request's")
	got := out.Data.(*ClickhouseData)
	assert.Equal(t, "ch2", got.Host)
	assert.Equal(t, 9000, got.Port)
	assert.Equal(t, "u", got.User)
	assert.True(t, *got.SSL)
	assert.Contains(t, out.Secrets, "password")
	assert.NotContains(t, out.Secrets, "client_cert_key")
}

func TestApplyPatch_WholeDataAndKind(t *testing.T) {
	row, data := storedConn()
	out, errs := applyPatch(row, data, Input{Kind: "clickhouse", Data: &ClickhouseData{Host: "ch2"}}, patch.Of("data"))
	require.Empty(t, errs)
	assert.Equal(t, 0, out.Data.(*ClickhouseData).Port, "a whole branch replaces the data")

	_, errs = applyPatch(row, data, Input{Kind: "docker", Data: &DockerData{Address: "x"}}, patch.Of("data.address"))
	assert.Contains(t, errs, "kind", "the kind cannot change through a field of another kind")

	_, errs = applyPatch(row, data, Input{Kind: "docker", Name: "Prod", Data: &DockerData{Address: "x"}}, patch.All())
	assert.Contains(t, errs, "kind", "nor through the whole object")

	_, errs = applyPatch(row, data, Input{Kind: "starrocks", Data: &StarrocksData{Host: "ch"}}, patch.Of("kind"))
	assert.Contains(t, errs, "kind", "nor named in the mask, even to a kind of the same shape")

	out, errs = applyPatch(row, data, Input{Kind: "clickhouse", Name: "Prod", Data: &ClickhouseData{Host: "ch"}}, patch.All())
	require.Empty(t, errs)
	assert.Equal(t, "clickhouse", out.Kind, "the same kind is not a change")
}
