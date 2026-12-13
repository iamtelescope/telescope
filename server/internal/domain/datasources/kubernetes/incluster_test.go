package kubernetes

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
)

func podFor(t *testing.T, api *httptest.Server, token string) string {
	t.Helper()
	d := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte(token), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(d, "ca.crt"), []byte(certPEM(api)), 0o600))
	t.Cleanup(incluster.SetServiceAccountDir(d))
	u, err := url.Parse(api.URL)
	require.NoError(t, err)
	host, port, err := net.SplitHostPort(u.Host)
	require.NoError(t, err)
	t.Setenv("KUBERNETES_SERVICE_HOST", host)
	t.Setenv("KUBERNETES_SERVICE_PORT", port)
	return d
}

func TestInCluster_TestConnectionUsesThePodToken(t *testing.T) {
	var auth atomic.Value
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(emptyNamespaceList))
	}))
	defer api.Close()
	podFor(t, api, "pod-token")

	body, err := json.Marshal(connData{AuthMode: authInCluster, ContextFilter: "ignored"})
	require.NoError(t, err)
	res, fieldErrs, err := New().TestConnection(context.Background(), body)
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.True(t, res.Result, res.Error)
	assert.Equal(t, 1, res.TotalContexts)
	assert.Equal(t, "Bearer pod-token", auth.Load())

	cfg, err := newInClusterConfig()
	require.NoError(t, err)
	assert.Equal(t, []kubeContext{{Name: "in-cluster", Cluster: "in-cluster", Namespace: "default"}}, cfg.listContexts())
}

func TestInCluster_TheTokenComesFromTheFile(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	defer api.Close()
	d := podFor(t, api, "pod-token")

	cfg, err := newInClusterConfig()
	require.NoError(t, err)
	assert.Empty(t, cfg.cluster.rest.BearerToken, "no copy of the token, so client-go reads the rotated file again")
	assert.Equal(t, filepath.Join(d, "token"), cfg.cluster.rest.BearerTokenFile)
	assert.Equal(t, filepath.Join(d, "ca.crt"), cfg.cluster.rest.CAFile)

	require.NoError(t, os.WriteFile(filepath.Join(d, "token"), []byte("rotated"), 0o600))
	again, err := newInClusterConfig()
	require.NoError(t, err)
	assert.Equal(t, cfg.hash, again.hash, "a rotation keeps the same cached clients and poller")
}

func TestInCluster_RefusesRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
	}))
	defer other.Close()
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer api.Close()
	podFor(t, api, "t")

	cfg, err := newInClusterConfig()
	require.NoError(t, err)
	cs, err := cfg.buildClient(incluster.ContextName)
	require.NoError(t, err)
	_, err = cs.CoreV1().Namespaces().List(context.Background(), metav1.ListOptions{})
	assert.ErrorIs(t, err, errRedirectRefused)
	assert.Zero(t, elsewhere.Load())
}

func TestInCluster_OutsideAPod(t *testing.T) {
	t.Cleanup(incluster.SetServiceAccountDir(t.TempDir()))
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	body, err := json.Marshal(connData{AuthMode: authInCluster})
	require.NoError(t, err)
	res, _, err := New().TestConnection(context.Background(), body)
	require.NoError(t, err)
	assert.False(t, res.Result)
	assert.Contains(t, res.Error, "in-cluster auth mode needs the server to run in a Kubernetes pod")
}
