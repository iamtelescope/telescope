package connections

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
)

func inPod(t *testing.T) {
	t.Helper()
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte("t"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(d, "ca.crt"), []byte("CA"), 0o600))
	t.Cleanup(incluster.SetServiceAccountDir(d))
	t.Setenv("KUBERNETES_SERVICE_HOST", "10.0.0.1")
	t.Setenv("KUBERNETES_SERVICE_PORT", "443")
}

func inClusterData() *KubernetesData {
	return &KubernetesData{AuthMode: KubernetesAuthInCluster}
}

func TestValidateKubernetes_InClusterHasNoFields(t *testing.T) {
	inPod(t)
	assert.Empty(t, validateData("kubernetes", inClusterData()))

	errs := validateData("kubernetes", &KubernetesData{
		AuthMode:       KubernetesAuthInCluster,
		Server:         "https://api:6443",
		CAData:         "CA",
		TLSServerName:  "api",
		ClientCertData: "CERT",
		KubeconfigPath: "~/.kube/config",
		ContextFilter:  ptr("prod"),
	})
	for _, field := range []string{"server", "ca_data", "tls_server_name", "client_cert_data", "kubeconfig_path", "context_filter"} {
		assert.Equal(t, field+" is not used when auth_mode is in_cluster", errs[field])
	}
}

func TestValidateKubernetes_InClusterNeedsAPod(t *testing.T) {
	t.Cleanup(incluster.SetServiceAccountDir(t.TempDir()))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")

	errs := validateData("kubernetes", inClusterData())
	assert.Contains(t, errs["auth_mode"], "needs the server to run in a Kubernetes pod")
}

func TestInCluster_TakesNoSecrets(t *testing.T) {
	d := inClusterData()
	assert.Empty(t, secretKeysFor("kubernetes", d))
	assert.Empty(t, validateSecretBag("kubernetes", d, secretBag{}))

	errs := foreignSecrets("kubernetes", d, SecretInput{"token": secret("t"), "kubeconfig": secret("apiVersion: v1")})
	assert.Equal(t, "token is not used when auth_mode is in_cluster", errs["token"])
	assert.Equal(t, "kubeconfig is not used when auth_mode is in_cluster", errs["kubeconfig"])

	assert.Empty(t, mergeSecrets("kubernetes", d, secretBag{"token": "stored"}, nil),
		"a move to in_cluster drops the stored token")
}
