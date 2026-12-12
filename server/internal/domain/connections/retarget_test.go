package connections

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
	"github.com/iamtelescope/telescope/internal/store"
)

func connWithSecrets(kind string, keys ...string) store.Connection {
	col, _ := json.Marshal(secretsColumn{Keys: keys, Envelope: json.RawMessage(`{}`)})
	return store.Connection{ID: 1, Kind: kind, Slug: "prod", Secrets: col}
}

func chData() *ClickhouseData {
	ssl, verify := true, true
	ca, sni := "CA-PEM", "ch.internal"
	return &ClickhouseData{Host: "ch", Port: 9440, User: "u", SSL: &ssl, Verify: &verify, CACert: &ca, ServerHostName: &sni}
}

func TestCheckRetarget_EveryDestinationFieldNeedsTheSecretsAgain(t *testing.T) {
	no, other := false, "other"
	for name, change := range map[string]func(d *ClickhouseData){
		"host":             func(d *ClickhouseData) { d.Host = "evil" },
		"port":             func(d *ClickhouseData) { d.Port = 9000 },
		"ssl":              func(d *ClickhouseData) { d.SSL = &no },
		"verify":           func(d *ClickhouseData) { d.Verify = &no },
		"ca_cert":          func(d *ClickhouseData) { d.CACert = &other },
		"ca_cert removed":  func(d *ClickhouseData) { d.CACert = nil },
		"server_host_name": func(d *ClickhouseData) { d.ServerHostName = &other },
	} {
		t.Run(name, func(t *testing.T) {
			after := chData()
			change(after)
			r, errs := checkRetarget(connWithSecrets("clickhouse", "password"), chData(), after, nil, false)
			assert.Nil(t, r)
			assert.Contains(t, errs, "password")
		})
	}
}

func TestCheckRetarget_OtherFieldsAreNotADestination(t *testing.T) {
	after := chData()
	after.User = "someone-else"
	cert := "CERT"
	after.ClientCert = &cert
	r, errs := checkRetarget(connWithSecrets("clickhouse", "password", "client_cert_key"), chData(), after, nil, false)
	assert.Nil(t, r)
	assert.Empty(t, errs, "user and the client certificate do not decide where the secrets go")

	empty := ""
	before, unset := chData(), chData()
	before.CACert, unset.CACert = nil, &empty
	_, errs = checkRetarget(connWithSecrets("clickhouse", "password"), before, unset, nil, false)
	assert.Empty(t, errs, "an absent and an empty CA certificate are the same destination")
}

func TestCheckRetarget_SuppliedOrClearedSecretsAreNotReused(t *testing.T) {
	after := chData()
	after.Host = "new"
	pw := crypto.NewSecretString("typed")
	conn := connWithSecrets("clickhouse", "client_cert_key", "password")

	_, errs := checkRetarget(conn, chData(), after, SecretInput{"password": &pw}, false)
	assert.Equal(t, FieldErrors{"client_cert_key": retargetMessage("clickhouse", "client_cert_key")}, errs,
		"every stored secret is needed, not only the password")

	r, errs := checkRetarget(conn, chData(), after, SecretInput{"password": &pw, "client_cert_key": nil}, false)
	assert.Empty(t, errs, "a cleared secret is a supplied one: nothing stored travels")
	assert.Nil(t, r)

	_, errs = checkRetarget(connWithSecrets("clickhouse"), chData(), after, nil, false)
	assert.Empty(t, errs, "nothing stored, nothing to protect")
}

func TestCheckRetarget_PermittedReportsWhatTravels(t *testing.T) {
	after := chData()
	after.Host, after.CACert = "new", nil
	r, errs := checkRetarget(connWithSecrets("clickhouse", "password", "client_cert_key"), chData(), after, nil, true)
	require.Empty(t, errs)
	require.NotNil(t, r)
	d := r.details(RetargetOnUpdate)
	assert.Equal(t, "update", d["operation"])
	assert.Equal(t, []string{"client_cert_key", "password"}, d["secrets"])
	assert.Equal(t, true, d["ca_cert_changed"])
	raw, err := json.Marshal(d)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"operation": "update",
		"from": {"host": "ch", "port": 9440, "ssl": true, "verify": true, "server_host_name": "ch.internal"},
		"to":   {"host": "new", "port": 9440, "ssl": true, "verify": true, "server_host_name": "ch.internal"},
		"ca_cert_changed": true,
		"secrets": ["client_cert_key", "password"]
	}`, string(raw), "the CA certificate itself never reaches the audit log")

	r, errs = checkRetarget(connWithSecrets("clickhouse", "password"), chData(), chData(), nil, true)
	assert.Empty(t, errs)
	assert.Nil(t, r, "no change of destination, no use of the permission")
}

func TestCheckRetarget_FailsClosed(t *testing.T) {
	_, errs := checkRetarget(connWithSecrets("clickhouse", "password"), nil, chData(), nil, false)
	assert.Contains(t, errs, "password", "unreadable stored data counts as another destination")

	broken := store.Connection{ID: 1, Kind: "clickhouse", Secrets: []byte("not json")}
	after := chData()
	after.Host = "new"
	_, errs = checkRetarget(broken, chData(), after, nil, false)
	assert.Contains(t, errs, "password", "an unreadable secrets column counts as every secret stored")
	assert.Contains(t, errs, "client_cert_key")
}

func TestCheckRetarget_StarrocksToo(t *testing.T) {
	before, after := StarrocksData(*chData()), StarrocksData(*chData())
	after.Port = 9030
	_, errs := checkRetarget(connWithSecrets("starrocks", "password"), &before, &after, nil, false)
	assert.Contains(t, errs, "password")
}

func TestCheckRetarget_OtherKindsHaveNoDestinationYet(t *testing.T) {
	r, errs := checkRetarget(connWithSecrets("docker"), &DockerData{Address: "a"}, &DockerData{Address: "b"}, nil, false)
	assert.Nil(t, r)
	assert.Empty(t, errs)
}
