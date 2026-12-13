package connections

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
)

func withKubeconfigPolicy(t *testing.T, p kubeconfig.Policy) {
	t.Helper()
	before := kubeconfig.CurrentPolicy()
	kubeconfig.SetPolicy(p)
	t.Cleanup(func() { kubeconfig.SetPolicy(before) })
}

func TestValidateKubernetes_TheSwitchRefusesTheKubeconfigMode(t *testing.T) {
	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: false})

	assert.Equal(t, kubeconfig.ErrDisabled.Error(), validateData("kubernetes", kubeconfigData(""))["auth_mode"],
		"pasted content is closed too")
	assert.Equal(t, kubeconfig.ErrDisabled.Error(), validateData("kubernetes", kubeconfigData("~/.kube/config"))["auth_mode"])
	assert.Empty(t, validateData("kubernetes", credentialsData()), "the switch is about kubeconfig only")
}

func TestValidateKubernetes_ThePathFollowsTheMasks(t *testing.T) {
	dir := t.TempDir()
	allowed := filepath.Join(dir, "config")
	require.NoError(t, os.WriteFile(allowed, []byte("apiVersion: v1"), 0o600))
	withKubeconfigPolicy(t, kubeconfig.Policy{Enabled: true, AllowedPaths: []string{allowed}})

	assert.Empty(t, validateData("kubernetes", kubeconfigData(allowed)))

	errs := validateData("kubernetes", kubeconfigData("/etc/hosts"))
	assert.Contains(t, errs["kubeconfig_path"], "outside the allowed paths: "+allowed)

	errs = validateData("kubernetes", kubeconfigData("config"))
	assert.Contains(t, errs["kubeconfig_path"], "absolute")
}

func TestKubeconfigPath_TakesNoContent(t *testing.T) {
	path := kubeconfigData("~/.kube/config")
	assert.Empty(t, secretKeysFor("kubernetes", path))

	errs := foreignSecrets("kubernetes", path, SecretInput{"kubeconfig": secret("apiVersion: v1")})
	assert.Equal(t, "send the kubeconfig content or kubeconfig_path, not both", errs["kubeconfig"])
	assert.Empty(t, foreignSecrets("kubernetes", path, SecretInput{"kubeconfig": nil}),
		"clearing the stored content is fine")

	assert.Empty(t, mergeSecrets("kubernetes", path, secretBag{"kubeconfig": "stored"}, nil),
		"a move to a path drops the stored content")
	assert.True(t, patchCoversEverySecret("kubernetes", path, nil), "a path needs no stored secret")
}
