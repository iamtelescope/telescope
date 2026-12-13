package kubernetes

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

const emptyNamespaceList = `{"kind":"NamespaceList","apiVersion":"v1","metadata":{},"items":[]}`

func certPEM(srv *httptest.Server) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}))
}

func clusterConn(srv *httptest.Server, token string) connData {
	return connData{AuthMode: authCredentials, Server: srv.URL, CAData: certPEM(srv), Token: token}
}

func TestClusterConfig_OneContextNamedAfterTheHost(t *testing.T) {
	cfg, err := newClusterConfig(connData{AuthMode: authCredentials, Server: "https://api.prod.example:6443/k8s", Token: "t"})
	require.NoError(t, err)
	assert.Equal(t, []kubeContext{{Name: "api.prod.example", Cluster: "api.prod.example", Namespace: "default"}}, cfg.listContexts())

	_, err = cfg.buildClient("other")
	assert.Error(t, err, "a cluster connection has one context only")
}

func TestClusterConfig_OnlyHTTPS(t *testing.T) {
	for _, server := range []string{"http://api:6443", "api:6443", "", "https://"} {
		_, err := newClusterConfig(connData{AuthMode: authCredentials, Server: server, Token: "t"})
		assert.Error(t, err, server)
	}
}

func TestClusterConfig_HashFollowsEveryField(t *testing.T) {
	base := connData{AuthMode: authCredentials, Server: "https://a", CAData: "CA", TLSServerName: "n", Token: "t"}
	a, err := newClusterConfig(base)
	require.NoError(t, err)
	for name, change := range map[string]func(*connData){
		"server": func(c *connData) { c.Server = "https://b" },
		"ca":     func(c *connData) { c.CAData = "CA2" },
		"sni":    func(c *connData) { c.TLSServerName = "m" },
		"token":  func(c *connData) { c.Token = "u" },
		"cert":   func(c *connData) { c.ClientCertData = "C" },
		"key":    func(c *connData) { c.ClientKeyData = "K" },
	} {
		cd := base
		change(&cd)
		b, err := newClusterConfig(cd)
		require.NoError(t, err)
		assert.NotEqual(t, a.hash, b.hash, name)
	}
}

func TestClusterClient_TestConnection(t *testing.T) {
	var auth atomic.Value
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(emptyNamespaceList))
	}))
	defer api.Close()

	body, err := json.Marshal(clusterConn(api, "the-token"))
	require.NoError(t, err)
	res, fieldErrs, err := New().TestConnection(context.Background(), body)
	require.NoError(t, err)
	require.Empty(t, fieldErrs)
	assert.True(t, res.Result, res.Error)
	assert.Equal(t, 1, res.TotalContexts)
	assert.Equal(t, "Bearer the-token", auth.Load())
}

func TestClusterClient_VerifiesTheCertificate(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(emptyNamespaceList))
	}))
	defer api.Close()

	cd := clusterConn(api, "t")
	cd.CAData = ""
	body, err := json.Marshal(cd)
	require.NoError(t, err)
	res, _, err := New().TestConnection(context.Background(), body)
	require.NoError(t, err)
	assert.False(t, res.Result, "without its CA the test server is not trusted")
	assert.Contains(t, res.Error, "certificate")
}

func TestClusterClient_RefusesRedirects(t *testing.T) {
	var elsewhere atomic.Int32
	other := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		_, _ = w.Write([]byte(emptyNamespaceList))
	}))
	defer other.Close()
	var auth atomic.Value
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth.Store(r.Header.Get("Authorization"))
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound)
	}))
	defer api.Close()

	cfg, err := newClusterConfig(clusterConn(api, "secret-token"))
	require.NoError(t, err)
	cs, err := cfg.buildClient(cfg.listContexts()[0].Name)
	require.NoError(t, err)
	_, err = cs.CoreV1().Namespaces().List(context.Background(), metav1.ListOptions{})
	require.Error(t, err)
	assert.ErrorIs(t, err, errRedirectRefused)
	assert.Equal(t, "Bearer secret-token", auth.Load(), "the API server itself got the token")
	assert.Zero(t, elsewhere.Load(), "the redirect target got nothing: not the token, not a request")
}

type dialRecorder struct {
	mu    sync.Mutex
	addrs []string
}

var errDialRecorded = errors.New("dial recorded")

func (d *dialRecorder) dial(_ context.Context, _, addr string) (net.Conn, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.addrs = append(d.addrs, addr)
	return nil, errDialRecorded
}

func (d *dialRecorder) seen() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.addrs...)
}

func TestClusterClient_IgnoresTheProxyFromTheEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.invalid:3128")
	t.Setenv("https_proxy", "http://proxy.invalid:3128")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")

	control := &dialRecorder{}
	hc, err := rest.HTTPClientFor(&rest.Config{Host: "https://api.test:6443", Dial: control.dial})
	require.NoError(t, err)
	_, _ = hc.Get("https://api.test:6443/api")
	if seen := control.seen(); len(seen) == 0 || seen[0] != "proxy.invalid:3128" {
		t.Skipf("net/http read the proxy environment before this test (it reads it once per process): %v", seen)
	}

	cfg, err := newClusterConfig(connData{AuthMode: authCredentials, Server: "https://api.test:6443", Token: "t"})
	require.NoError(t, err)
	rec := &dialRecorder{}
	cfg.cluster.rest.Dial = rec.dial
	cs, err := cfg.buildClient("api.test")
	require.NoError(t, err)
	_, err = cs.CoreV1().Namespaces().List(context.Background(), metav1.ListOptions{})
	require.Error(t, err)
	seen := rec.seen()
	require.NotEmpty(t, seen)
	for _, addr := range seen {
		assert.Equal(t, "api.test:6443", addr, "the cluster is dialled directly, never through the proxy")
	}
}
