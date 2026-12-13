package connections

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/datasources/incluster"
	"github.com/iamtelescope/telescope/internal/domain/datasources/kubeconfig"
)

var SupportedKinds = []string{"clickhouse", "starrocks", "docker", "kubernetes"}

const kindUnsupportedMessage = "Only these kinds are supported: clickhouse, starrocks, docker, kubernetes"

var ErrUnsupportedKind = errors.New("connections: unsupported kind")

func ValidateSecretInput(kind string, in SecretInput) (map[string]string, error) {
	secretKeys, ok := SecretKeys(kind)
	if !ok {
		return nil, ErrUnsupportedKind
	}
	errs := map[string]string{}
	for key, value := range in {
		if !slices.Contains(secretKeys, key) {
			errs[key] = fmt.Sprintf("%s is not a secret field of a %s connection", key, kind)
			continue
		}
		if value != nil && value.Len() > secretMaxBytes {
			errs[key] = fmt.Sprintf("%s must be %d bytes or fewer", key, secretMaxBytes)
		}
	}
	if len(errs) > 0 {
		return errs, nil
	}
	return nil, nil
}

func secretSupplied(in SecretInput, key string) bool {
	v, present := in[key]
	return present && v != nil && !v.IsEmpty()
}

func foreignSecrets(kind string, d Data, in SecretInput) map[string]string {
	if kind != "kubernetes" {
		return nil
	}
	mode := kubernetesAuthMode(d)
	keys := secretKeysFor(kind, d)
	errs := map[string]string{}
	for key := range in {
		if !secretSupplied(in, key) || slices.Contains(keys, key) {
			continue
		}
		if key == "kubeconfig" && kubeconfigFromPath(d) {
			errs[key] = "send the kubeconfig content or kubeconfig_path, not both"
			continue
		}
		errs[key] = fmt.Sprintf("%s is not used when auth_mode is %s", key, mode)
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func validateSecretBag(kind string, d Data, bag secretBag) map[string]string {
	if kind != "kubernetes" {
		return nil
	}
	k, ok := d.(*KubernetesData)
	if !ok || k == nil {
		return nil
	}
	switch k.AuthMode {
	case KubernetesAuthCredentials:
		return validateClusterCredentials(k.ClientCertData, bag)
	case KubernetesAuthInCluster:
		return nil
	}
	if k.KubeconfigPath == "" && bag["kubeconfig"] == "" {
		return map[string]string{"kubeconfig": "the kubeconfig content or kubeconfig_path is required"}
	}
	return nil
}

func validateClusterCredentials(clientCert string, bag secretBag) map[string]string {
	token, key := bag["token"] != "", bag["client_key_data"] != ""
	cert := clientCert != ""
	switch {
	case token && (cert || key):
		msg := "use a token or a client certificate, not both"
		errs := map[string]string{"token": msg}
		if cert {
			errs["client_cert_data"] = msg
		}
		if key {
			errs["client_key_data"] = msg
		}
		return errs
	case token:
		return nil
	case cert && !key:
		return map[string]string{"client_key_data": "the client certificate needs its key"}
	case key && !cert:
		return map[string]string{"client_cert_data": "the client key needs its certificate"}
	case !cert:
		return map[string]string{"token": "a token, or a client certificate with its key, is required"}
	}
	return nil
}

const (
	minPort = 1
	maxPort = 65535
)

func validateClickhouseStarrocksFields(in ClickhouseData) map[string]string {
	errs := map[string]string{}
	if in.Host == "" {
		errs["host"] = "host is required"
	}
	switch {
	case in.Port == 0:
		errs["port"] = "port is required"
	case in.Port < minPort || in.Port > maxPort:
		errs["port"] = fmt.Sprintf("port must be between %d and %d", minPort, maxPort)
	}
	if in.User == "" {
		errs["user"] = "user is required"
	}
	if in.SSL == nil {
		errs["ssl"] = "ssl is required"
	}
	if in.Verify == nil {
		errs["verify"] = "verify is required"
	}
	return errs
}

func validateDockerFields(in DockerData) map[string]string {
	if in.Address == "" {
		return map[string]string{"address": "address is required"}
	}
	return nil
}

const secretMaxBytes = 1 << 20

func validateKubernetesFields(in KubernetesData) map[string]string {
	errs := map[string]string{}
	if in.MaxConcurrentRequests != nil && *in.MaxConcurrentRequests < 1 {
		errs["max_concurrent_requests"] = "Ensure this value is greater than or equal to 1."
	}
	notUsed := func(field string, set bool) {
		if set {
			errs[field] = fmt.Sprintf("%s is not used when auth_mode is %s", field, in.AuthMode)
		}
	}
	switch in.AuthMode {
	case KubernetesAuthCredentials:
		if msg := validateClusterServer(in.Server); msg != "" {
			errs["server"] = msg
		}
		if in.CAData != "" && !pemHasCertificate(in.CAData) {
			errs["ca_data"] = "ca_data must hold at least one PEM certificate"
		}
		if in.ClientCertData != "" && !pemHasCertificate(in.ClientCertData) {
			errs["client_cert_data"] = "client_cert_data must hold a PEM certificate"
		}
		notUsed("kubeconfig_path", in.KubeconfigPath != "")
		notUsed("context_filter", in.ContextFilter != nil && *in.ContextFilter != "")
	case KubernetesAuthKubeconfig:
		policy := kubeconfig.CurrentPolicy()
		if !policy.Enabled {
			errs["auth_mode"] = kubeconfig.ErrDisabled.Error()
		} else if in.KubeconfigPath != "" {
			if _, err := policy.ResolvePath(in.KubeconfigPath); err != nil {
				errs["kubeconfig_path"] = err.Error()
			}
		}
		notUsed("server", in.Server != "")
		notUsed("ca_data", in.CAData != "")
		notUsed("tls_server_name", in.TLSServerName != "")
		notUsed("client_cert_data", in.ClientCertData != "")
	case KubernetesAuthInCluster:
		if _, err := incluster.Detect(); err != nil {
			errs["auth_mode"] = err.Error()
		}
		notUsed("server", in.Server != "")
		notUsed("ca_data", in.CAData != "")
		notUsed("tls_server_name", in.TLSServerName != "")
		notUsed("client_cert_data", in.ClientCertData != "")
		notUsed("kubeconfig_path", in.KubeconfigPath != "")
		notUsed("context_filter", in.ContextFilter != nil && *in.ContextFilter != "")
	case "":
		errs["auth_mode"] = "auth_mode is required: credentials, kubeconfig or in_cluster"
	default:
		errs["auth_mode"] = fmt.Sprintf("auth_mode must be credentials, kubeconfig or in_cluster, not %q", in.AuthMode)
	}
	return errs
}

func validateClusterServer(server string) string {
	if server == "" {
		return "server is required"
	}
	u, err := url.Parse(server)
	if err != nil {
		return "server must be a URL: https://host[:port]"
	}
	switch {
	case u.Scheme != "https":
		return "server must be an https URL"
	case u.Hostname() == "":
		return "server must name a host"
	case u.User != nil:
		return "server must not carry a user name or password"
	case u.RawQuery != "" || u.Fragment != "":
		return "server must not have a query or a fragment"
	}
	return ""
}

func pemHasCertificate(s string) bool {
	rest := []byte(s)
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			return false
		}
		if block.Type == "CERTIFICATE" {
			if _, err := x509.ParseCertificate(block.Bytes); err == nil {
				return true
			}
		}
	}
}
