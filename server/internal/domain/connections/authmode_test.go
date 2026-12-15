package connections

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func k8sMode(mode string) *KubernetesData { return &KubernetesData{AuthMode: mode} }

func TestAuthModeSwitchNeedsCreate(t *testing.T) {
	cases := []struct {
		name          string
		before, after Data
		want          bool
	}{
		{"credentials to kubeconfig", k8sMode(KubernetesAuthCredentials), k8sMode(KubernetesAuthKubeconfig), true},
		{"credentials to in_cluster", k8sMode(KubernetesAuthCredentials), k8sMode(KubernetesAuthInCluster), true},
		{"kubeconfig to in_cluster", k8sMode(KubernetesAuthKubeconfig), k8sMode(KubernetesAuthInCluster), true},
		{"in_cluster to kubeconfig", k8sMode(KubernetesAuthInCluster), k8sMode(KubernetesAuthKubeconfig), true},
		{"unreadable stored data to kubeconfig", nil, k8sMode(KubernetesAuthKubeconfig), true},
		{"kubeconfig stays kubeconfig", k8sMode(KubernetesAuthKubeconfig), k8sMode(KubernetesAuthKubeconfig), false},
		{"in_cluster stays in_cluster", k8sMode(KubernetesAuthInCluster), k8sMode(KubernetesAuthInCluster), false},
		{"kubeconfig to credentials", k8sMode(KubernetesAuthKubeconfig), k8sMode(KubernetesAuthCredentials), false},
		{"credentials stays credentials", k8sMode(KubernetesAuthCredentials), k8sMode(KubernetesAuthCredentials), false},
		{"other kinds", &DockerData{Address: "a"}, &DockerData{Address: "b"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			assert.Equal(t, c.want, authModeSwitchNeedsCreate(c.before, c.after))
		})
	}
}
