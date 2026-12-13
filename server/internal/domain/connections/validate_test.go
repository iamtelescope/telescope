package connections

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/crypto"
)

func ptr[T any](v T) *T { return &v }

func secret(v string) *crypto.Secret {
	s := crypto.NewSecretString(v)
	return &s
}

func validClickhouse() ClickhouseData {
	return ClickhouseData{Host: "ch.example.com", Port: 8443, User: "default", SSL: ptr(true), Verify: ptr(true)}
}

func TestUnsupportedKindReachesTheUserAsAFieldError(t *testing.T) {
	errs := validateTopLevel(Input{Name: "x", Kind: "redis"})
	assert.Equal(t, kindUnsupportedMessage, errs["kind"],
		"the kind gate runs before validateData, so an unknown kind never surfaces as an opaque failure")
}

func TestSupportedKindsMatchTheSecretKeyTable(t *testing.T) {
	for _, kind := range SupportedKinds {
		_, ok := SecretKeys(kind)
		assert.True(t, ok, "%q passes the kind gate but has no secret-key entry", kind)
	}
	for kind := range secretKeysByKind {
		assert.Contains(t, SupportedKinds, kind)
	}
}

func TestSupportedKindsAllHaveData(t *testing.T) {
	for _, kind := range SupportedKinds {
		d := NewData(kind)
		require.NotNil(t, d, "%q has no data type", kind)
		assert.Equal(t, kind, d.dataKind())
	}
	assert.Nil(t, NewData("redis"))
}

func TestValidateClickhouse_HappyPath(t *testing.T) {
	d := validClickhouse()
	assert.Empty(t, validateData("clickhouse", &d))
}

func TestValidateData_Required(t *testing.T) {
	assert.Equal(t, FieldErrors{"data": "data is required"}, validateData("docker", nil))
	assert.Equal(t, FieldErrors{"data": "data is required"}, validateData("docker", (*DockerData)(nil)),
		"a typed nil must not be dereferenced")
}

func TestValidateData_KindMismatch(t *testing.T) {
	errs := validateData("clickhouse", &DockerData{Address: "unix:///x"})
	assert.Contains(t, errs["data"], "docker")
	assert.Contains(t, errs["data"], "clickhouse")

	d := StarrocksData(validClickhouse())
	assert.Contains(t, validateData("clickhouse", &d), "data",
		"starrocks and clickhouse share fields but are different kinds")
}

func TestValidateSecretInput_UnknownKey(t *testing.T) {
	errs, err := ValidateSecretInput("clickhouse", SecretInput{"kubeconfig": secret("x")})
	require.NoError(t, err)
	assert.Contains(t, errs["kubeconfig"], "not a secret field")
}

func TestValidateSecretInput_UnsupportedKind(t *testing.T) {
	_, err := ValidateSecretInput("redis", SecretInput{})
	assert.ErrorIs(t, err, ErrUnsupportedKind)
}

func TestValidateSecretInput_SizeCap(t *testing.T) {
	in := SecretInput{"kubeconfig": secret(strings.Repeat("a", secretMaxBytes+1))}
	errs, err := ValidateSecretInput("kubernetes", in)
	require.NoError(t, err)
	assert.Contains(t, errs["kubeconfig"], "bytes or fewer",
		"oversized secrets must be rejected to prevent DB bloat")
}

func TestMergeSecrets_AbsentValueNull(t *testing.T) {
	stored := secretBag{"password": "old", "client_cert_key": "key"}

	assert.Equal(t, stored, mergeSecrets("clickhouse", nil, stored, SecretInput{}),
		"an absent key keeps the stored value")

	assert.Equal(t, secretBag{"password": "new", "client_cert_key": "key"},
		mergeSecrets("clickhouse", nil, stored, SecretInput{"password": secret("new")}),
		"a value replaces the stored one")

	assert.Equal(t, secretBag{"client_cert_key": "key"},
		mergeSecrets("clickhouse", nil, stored, SecretInput{"password": nil}),
		"explicit null clears the key")

	assert.Equal(t, secretBag{"client_cert_key": "key"},
		mergeSecrets("clickhouse", nil, stored, SecretInput{"password": secret("")}),
		"an empty string clears the key")

	assert.Empty(t, mergeSecrets("docker", nil, stored, nil),
		"a kind with no secret fields keeps an empty bag")

	assert.Equal(t, secretBag{},
		mergeSecrets("kubernetes", kubeconfigData(""), stored, nil),
		"changing kind drops secrets the new kind does not define")

	k8s := secretBag{"kubeconfig": "cfg", "token": "t"}
	assert.Equal(t, secretBag{"token": "t"}, mergeSecrets("kubernetes", credentialsData(), k8s, nil),
		"cluster credentials keep only their own secrets")
	assert.Equal(t, secretBag{"kubeconfig": "cfg"}, mergeSecrets("kubernetes", kubeconfigData(""), k8s, nil),
		"a kubeconfig connection keeps only the kubeconfig")
}

func TestPresenceMap_CoversEveryDefinedKey(t *testing.T) {
	pm := presenceMap("clickhouse", []string{"password"})
	assert.Equal(t, PresenceMap{
		"password":        {Set: true},
		"client_cert_key": {Set: false},
	}, pm)

	assert.Equal(t, PresenceMap{}, presenceMap("docker", nil))
}

func TestValidateClickhouse_PortRange(t *testing.T) {
	tests := []struct {
		name    string
		port    int
		wantErr string
	}{
		{"negative", -1, "port must be between 1 and 65535"},
		{"zero (required wording)", 0, "port is required"},
		{"above max", 65536, "port must be between 1 and 65535"},
		{"huge", 99999999, "port must be between 1 and 65535"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := validClickhouse()
			d.Port = tc.port
			errs := validateData("clickhouse", &d)
			assert.Equal(t, tc.wantErr, errs["port"],
				"port %d should fail with %q", tc.port, tc.wantErr)
		})
	}
}

func TestValidateClickhouse_RequiredFields(t *testing.T) {
	errs := validateData("clickhouse", &ClickhouseData{})
	assert.Contains(t, errs, "host")
	assert.Contains(t, errs, "port")
	assert.Contains(t, errs, "user")
	assert.Contains(t, errs, "ssl")
	assert.Contains(t, errs, "verify")
}

func TestValidateClickhouse_StarrocksShare(t *testing.T) {
	d := StarrocksData{Host: "sr", Port: 9030, User: "u", SSL: ptr(true), Verify: ptr(true)}
	assert.Empty(t, validateData("starrocks", &d))

	assert.Contains(t, validateData("starrocks", &StarrocksData{}), "host",
		"starrocks runs the same field checks as clickhouse")
}

func TestValidateDocker(t *testing.T) {
	assert.Empty(t, validateData("docker", &DockerData{Address: "unix:///var/run/docker.sock"}))
	assert.Contains(t, validateData("docker", &DockerData{}), "address")
}

func TestValidateKubernetes_Happy(t *testing.T) {
	d := KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigHash: "abc123"}
	assert.Empty(t, validateData("kubernetes", &d))
}

func TestValidateKubernetes_MissingFields(t *testing.T) {
	assert.Equal(t, "auth_mode is required: credentials, kubeconfig or in_cluster",
		validateData("kubernetes", &KubernetesData{})["auth_mode"])
	assert.Contains(t, validateData("kubernetes", &KubernetesData{AuthMode: "pod"})["auth_mode"], "must be credentials, kubeconfig or in_cluster")

	errs := validateData("kubernetes", &KubernetesData{AuthMode: KubernetesAuthKubeconfig})

	assert.NotContains(t, errs, "kubeconfig_hash", "the server computes the hash")
	assert.Empty(t, errs, "no path means pasted content")
	assert.NotContains(t, errs, "kubeconfig",
		"the kubeconfig itself is validated as a secret, not as data")
}

func TestValidateKubernetes_MaxConcurrentRequestsMin(t *testing.T) {
	d := KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigHash: "y", MaxConcurrentRequests: ptr(0)}
	assert.Contains(t, validateData("kubernetes", &d)["max_concurrent_requests"], "greater than or equal to 1")
}

func TestValidateSecretBag_KubeconfigRequired(t *testing.T) {
	assert.Contains(t, validateSecretBag("kubernetes", kubeconfigData(""), secretBag{}), "kubeconfig")
	assert.Empty(t, validateSecretBag("kubernetes", kubeconfigData(""), secretBag{"kubeconfig": "x"}))
	assert.Empty(t, validateSecretBag("kubernetes", kubeconfigData("~/.kube/config"), secretBag{}),
		"a path needs no content")
	assert.Empty(t, validateSecretBag("clickhouse", nil, secretBag{}))
}

func TestValidateTopLevel_NameIsAnyNonBlankText(t *testing.T) {
	for _, name := range []string{"", "  ", "\t"} {
		errs := validateTopLevel(Input{Name: name, Kind: "clickhouse"})
		if errs["name"] != "name is required" {
			t.Errorf("name %q: got %q, want name is required", name, errs["name"])
		}
	}

	for _, name := range []string{"prod-clickhouse", "ClickHouse (EU)", "ch_1", "-prod-", "Логи", "---"} {
		errs := validateTopLevel(Input{Name: name, Kind: "clickhouse"})
		if errs["name"] != "" {
			t.Errorf("name %q was rejected: %s", name, errs["name"])
		}
	}
}
