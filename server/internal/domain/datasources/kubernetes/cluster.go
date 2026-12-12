package kubernetes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"

	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
)

var errRedirectRefused = errors.New("the API server answered with a redirect; a cluster reached by credentials or from the pod does not follow redirects")

type clusterCredentials struct {
	name string
	rest *rest.Config
}

const (
	clientQPS   = 100
	clientBurst = 200
)

func noProxy(*http.Request) (*url.URL, error) { return nil, nil }

func refuseRedirect(*http.Request, []*http.Request) error { return errRedirectRefused }

func newClusterConfig(cd connData) (*kubeConfig, error) {
	u, err := url.Parse(cd.Server)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil, errors.New("server must be an https URL")
	}
	cfg := &rest.Config{
		Host:        cd.Server,
		BearerToken: cd.Token,
		Proxy:       noProxy,
		TLSClientConfig: rest.TLSClientConfig{
			ServerName: cd.TLSServerName,
			CAData:     bytesOrNil(cd.CAData),
			CertData:   bytesOrNil(cd.ClientCertData),
			KeyData:    bytesOrNil(cd.ClientKeyData),
		},
	}
	identity, err := json.Marshal([]string{cd.Server, cd.CAData, cd.TLSServerName, cd.ClientCertData, cd.Token, cd.ClientKeyData})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(identity)
	return &kubeConfig{
		hash:    hex.EncodeToString(sum[:]),
		cluster: &clusterCredentials{name: u.Hostname(), rest: cfg},
	}, nil
}

func newInClusterConfig() (*kubeConfig, error) {
	pod, err := incluster.Detect()
	if err != nil {
		return nil, err
	}
	cfg := &rest.Config{
		Host:            pod.Host,
		BearerTokenFile: pod.TokenFile,
		Proxy:           noProxy,
		TLSClientConfig: rest.TLSClientConfig{CAFile: pod.CAFile},
	}
	identity, err := json.Marshal([]string{incluster.ContextName, pod.Host, pod.CAFile, pod.TokenFile})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(identity)
	return &kubeConfig{
		hash:    hex.EncodeToString(sum[:]),
		cluster: &clusterCredentials{name: incluster.ContextName, rest: cfg},
	}, nil
}

func bytesOrNil(s string) []byte {
	if s == "" {
		return nil
	}
	return []byte(s)
}

func (c *clusterCredentials) buildClient(contextName string) (*kubernetes.Clientset, error) {
	if contextName != c.name {
		return nil, fmt.Errorf("context %q: the connection reaches only %q", contextName, c.name)
	}
	cfg := rest.CopyConfig(c.rest)
	if cfg.ExecProvider != nil || cfg.AuthProvider != nil {
		return nil, errors.New("a cluster reached by credentials or from the pod runs no credential plugin")
	}
	cfg.Proxy = noProxy
	cfg.QPS = clientQPS
	cfg.Burst = clientBurst
	hc, err := rest.HTTPClientFor(cfg)
	if err != nil {
		return nil, fmt.Errorf("context %q: %w", contextName, err)
	}
	hc.CheckRedirect = refuseRedirect
	cs, err := kubernetes.NewForConfigAndClient(cfg, hc)
	if err != nil {
		return nil, fmt.Errorf("context %q: %w", contextName, err)
	}
	return cs, nil
}
