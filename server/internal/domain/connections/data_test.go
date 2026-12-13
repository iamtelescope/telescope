package connections

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestData_RoundTripsThroughStorage(t *testing.T) {
	cases := map[string]Data{
		"clickhouse": &ClickhouseData{
			Host: "h", Port: 8123, User: "u", SSL: ptr(true), Verify: ptr(false),
			CACert: ptr("CA"), ClientCert: ptr("CERT"), ServerHostName: ptr("sni"),
		},
		"starrocks":  &StarrocksData{Host: "sr", Port: 9030, User: "u", SSL: ptr(false), Verify: ptr(true)},
		"docker":     &DockerData{Address: "unix:///var/run/docker.sock"},
		"kubernetes": &KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigPath: "~/.kube/config", ContextFilter: ptr("prod-*"), MaxConcurrentRequests: ptr(4)},
	}
	for kind, d := range cases {
		t.Run(kind, func(t *testing.T) {
			encoded, err := encodeData(d)
			require.NoError(t, err)
			back, err := decodeStoredData(kind, encoded)
			require.NoError(t, err)
			assert.Equal(t, d, back)
		})
	}
}

func TestData_EncodesTheStoredFormat(t *testing.T) {
	encoded, err := encodeData(&ClickhouseData{Host: "h", Port: 8123, User: "u", SSL: ptr(true), Verify: ptr(true),
		CACert: ptr("CA"), ClientCert: ptr("CERT"), ServerHostName: ptr("sni")})
	require.NoError(t, err)
	assert.JSONEq(t, `{"host":"h","port":8123,"user":"u","ssl":true,"verify":true,`+
		`"ca_cert":"CA","client_cert":"CERT","server_host_name":"sni"}`, string(encoded))

	encoded, err = encodeData(&StarrocksData{Host: "h", Port: 9030, User: "u", SSL: ptr(false), Verify: ptr(false)})
	require.NoError(t, err)
	assert.JSONEq(t, `{"host":"h","port":9030,"user":"u","ssl":false,"verify":false}`, string(encoded),
		"absent optionals are not materialised as null, and starrocks stores what clickhouse does")

	encoded, err = encodeData(&KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigHash: "abc"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"auth_mode":"kubeconfig","kubeconfig_hash":"abc"}`, string(encoded))

	encoded, err = encodeData(&KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigPath: "~/.kube/config"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"auth_mode":"kubeconfig","kubeconfig_path":"~/.kube/config"}`, string(encoded))

	encoded, err = encodeData(&KubernetesData{AuthMode: KubernetesAuthCredentials, Server: "https://k8s:6443",
		CAData: "CA", TLSServerName: "api", ClientCertData: "CERT"})
	require.NoError(t, err)
	assert.JSONEq(t, `{"auth_mode":"credentials","server":"https://k8s:6443","ca_data":"CA",`+
		`"tls_server_name":"api","client_cert_data":"CERT"}`, string(encoded),
		"cluster credentials store none of the kubeconfig fields")
}

func TestData_ReadsRowsWrittenBeforeTheTypes(t *testing.T) {
	rows := map[string]string{
		"clickhouse": `{"host":"ch","port":8443,"user":"default","ssl":true,"verify":true,"ca_cert":"CA"}`,
		"starrocks":  `{"host":"sr","port":9030,"user":"root","ssl":false,"verify":false}`,
		"docker":     `{"address":"unix:///var/run/docker.sock"}`,
		"kubernetes": `{"auth_mode":"kubeconfig","kubeconfig_path":"~/.kube/config","context_filter":"prod","max_concurrent_requests":2}`,
	}
	for kind, raw := range rows {
		t.Run(kind, func(t *testing.T) {
			d, err := decodeStoredData(kind, json.RawMessage(raw))
			require.NoError(t, err)
			assert.Equal(t, kind, d.dataKind())
			encoded, err := encodeData(d)
			require.NoError(t, err)
			assert.JSONEq(t, raw, string(encoded), "nothing in a stored row is lost on the way through the type")
		})
	}
}

func TestData_KubernetesRowWithoutAuthModeIsAKubeconfig(t *testing.T) {
	d, err := decodeStoredData("kubernetes", json.RawMessage(`{"kubeconfig_hash":"h"}`))
	require.NoError(t, err)
	assert.Equal(t, KubernetesAuthKubeconfig, d.(*KubernetesData).AuthMode,
		"rows written before the auth modes are kubeconfig connections")
}

func TestData_StoredNullIsNoData(t *testing.T) {
	for _, raw := range []string{"", "null"} {
		d, err := decodeStoredData("docker", json.RawMessage(raw))
		require.NoError(t, err)
		assert.Nil(t, d)
	}
}

func TestData_StoredUnknownKindIsAnError(t *testing.T) {
	_, err := decodeStoredData("redis", json.RawMessage(`{}`))
	assert.ErrorIs(t, err, ErrUnsupportedKind)
}

func TestKubeconfigHash_IsTheSHA256OfTheSecret(t *testing.T) {
	in := &KubernetesData{KubeconfigHash: "sent-by-client"}
	out := withKubeconfigHash(in, secretBag{"kubeconfig": "apiVersion: v1"}).(*KubernetesData)
	assert.Equal(t, "f15401546056c580a76c2c3fd86b1ad831a4d70b92c3d474fd6950935fff6f27", out.KubeconfigHash)
	assert.Equal(t, "sent-by-client", in.KubeconfigHash, "the caller's struct is not changed")
	assert.Empty(t, withKubeconfigHash(in, secretBag{}).(*KubernetesData).KubeconfigHash)
	docker := &DockerData{Address: "x"}
	assert.Same(t, docker, withKubeconfigHash(docker, secretBag{}))
}
