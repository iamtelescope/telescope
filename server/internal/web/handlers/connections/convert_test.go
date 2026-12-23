package connections

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
)

func TestDecodeData_RejectsSecretKeysInData(t *testing.T) {
	tests := []struct {
		kind string
		body string
		key  string
	}{
		{"clickhouse", `{"host":"h","port":1,"user":"u","ssl":true,"verify":true,"password":"p"}`, "password"},
		{"clickhouse", `{"host":"h","port":1,"user":"u","ssl":true,"verify":true,"client_cert_key":"k"}`, "client_cert_key"},
		{"starrocks", `{"host":"h","port":1,"user":"u","ssl":true,"verify":true,"password":""}`, "password"},
		{"kubernetes", `{"auth_mode":"kubeconfig","kubeconfig":"x","kubeconfig_hash":"y"}`, "kubeconfig"},
	}
	for _, tc := range tests {
		t.Run(tc.kind+"/"+tc.key, func(t *testing.T) {
			_, errs := decodeData(tc.kind, json.RawMessage(tc.body))
			assert.Contains(t, errs[tc.key], "must be sent in secrets",
				"a secret key in data must be rejected structurally")
		})
	}
}

func encodedData(t *testing.T, kind, raw string) map[string]any {
	t.Helper()
	d, errs := decodeData(kind, json.RawMessage(raw))
	require.Empty(t, errs)
	out, err := json.Marshal(d)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(out, &m))
	return m
}

func TestDecodeData_DropsSecretsWhateverTheirCase(t *testing.T) {
	for _, alias := range []string{"Password", "PASSWORD", "PassWord"} {
		raw := `{"host":"h","port":8123,"user":"u","ssl":false,"verify":false,"` + alias + `":"pw"}`
		for k, v := range encodedData(t, "clickhouse", raw) {
			if s, ok := v.(string); ok && s == "pw" {
				t.Fatalf("alias %q survived decoding as %q", alias, k)
			}
		}
	}
}

func TestDecodeData_DropsCertKeyAliasesAndUnknownFields(t *testing.T) {
	m := encodedData(t, "clickhouse",
		`{"host":"h","port":8123,"user":"u","ssl":false,"verify":false,`+
			`"Client_Cert_Key":"KEY","keyfile":"/etc/k.pem","whatever":1}`)
	for _, k := range []string{"Client_Cert_Key", "client_cert_key", "keyfile", "whatever"} {
		assert.NotContains(t, m, k)
	}

	m = encodedData(t, "kubernetes",
		`{"kubeconfig_hash":"abc","kubeconfig_is_local":false,"KubeConfig":"apiVersion: v1"}`)
	assert.NotContains(t, m, "KubeConfig")
	assert.NotContains(t, m, "kubeconfig_is_local", "the flag is gone: a path is kubeconfig_path")
	assert.NotContains(t, m, "kubeconfig_hash", "no hash of a secret goes out, even from an old row")

	m = encodedData(t, "docker", `{"address":"unix:///var/run/docker.sock","extra":"x"}`)
	assert.Equal(t, map[string]any{"address": "unix:///var/run/docker.sock"}, m)
}

func TestDecodeData_KeepsEveryDeclaredField(t *testing.T) {
	m := encodedData(t, "clickhouse", `{"host":"h","port":8123,"user":"u","ssl":true,"verify":true,`+
		`"ca_cert":"CA","client_cert":"CERT","server_host_name":"sni"}`)
	assert.Equal(t, map[string]any{
		"host": "h", "port": float64(8123), "user": "u",
		"ssl": true, "verify": true,
		"ca_cert": "CA", "client_cert": "CERT",
		"server_host_name": "sni",
	}, m)
}

func TestDecodeData_Shapes(t *testing.T) {
	d, errs := decodeData("docker", nil)
	assert.Nil(t, d, "absent data is left for the domain to call required")
	assert.Empty(t, errs)

	d, errs = decodeData("redis", json.RawMessage(`{}`))
	assert.Nil(t, d, "an unknown kind is left for the domain to report")
	assert.Empty(t, errs)

	d, errs = decodeData("docker", json.RawMessage(`null`))
	assert.Empty(t, errs)
	assert.Equal(t, &connsdomain.DockerData{}, d, "null reads as an empty configuration, so the fields are reported")

	_, errs = decodeData("docker", json.RawMessage(`{not-json}`))
	assert.Contains(t, errs["data"], "invalid data shape",
		"unparseable JSON must land under the `data` key, not per-field")
}

func TestParseSecretInput_Shapes(t *testing.T) {
	empty, errs := parseSecretInput(nil)
	require.Empty(t, errs)
	assert.Empty(t, empty)

	empty, errs = parseSecretInput(json.RawMessage(`null`))
	require.Empty(t, errs)
	assert.Empty(t, empty)

	_, errs = parseSecretInput(json.RawMessage(`{"password":42}`))
	assert.Contains(t, errs, "secrets")

	in, errs := parseSecretInput(json.RawMessage(`{"password":null,"client_cert_key":"k"}`))
	require.Empty(t, errs)
	require.Contains(t, in, "password")
	assert.Nil(t, in["password"], "explicit null must survive as a nil pointer (clear)")
	require.NotNil(t, in["client_cert_key"])
	assert.Equal(t, "k", in["client_cert_key"].RevealString())
}

func TestConnectionResponse_SecretsCarryRevisionAndChangeTimeNeverTheValue(t *testing.T) {
	changed := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	out, err := json.Marshal(toConnectionResponse(connsdomain.Connection{
		Kind: "clickhouse",
		Secrets: connsdomain.PresenceMap{
			"password":        {Set: true, Revision: "r1", ChangedAt: &changed},
			"client_cert_key": {Set: false},
		},
	}))
	require.NoError(t, err)
	var m struct {
		Secrets map[string]map[string]any `json:"secrets"`
	}
	require.NoError(t, json.Unmarshal(out, &m))
	assert.Equal(t, map[string]any{"set": true, "revision": "r1", "changed_at": "2026-12-21T10:00:00Z"}, m.Secrets["password"])
	assert.Equal(t, map[string]any{"set": false}, m.Secrets["client_cert_key"])
}
