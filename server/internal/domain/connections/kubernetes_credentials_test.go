package connections

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/store"
)

var testCertPEM = func() string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}()

func credentialsData() *KubernetesData {
	return &KubernetesData{
		AuthMode:      KubernetesAuthCredentials,
		Server:        "https://api.prod.example:6443",
		CAData:        testCertPEM,
		TLSServerName: "api.internal",
	}
}

func kubeconfigData(path string) *KubernetesData {
	return &KubernetesData{AuthMode: KubernetesAuthKubeconfig, KubeconfigPath: path}
}

func TestValidateKubernetesCredentials_Happy(t *testing.T) {
	assert.Empty(t, validateData("kubernetes", credentialsData()))

	bare := &KubernetesData{AuthMode: KubernetesAuthCredentials, Server: "https://10.0.0.1/k8s/clusters/c-1"}
	assert.Empty(t, validateData("kubernetes", bare), "no CA means the system roots; a path is allowed")
}

func TestValidateKubernetesCredentials_ServerIsHTTPSOnly(t *testing.T) {
	for server, want := range map[string]string{
		"":                         "server is required",
		"http://api:6443":          "server must be an https URL",
		"api.prod.example:6443":    "server must be an https URL",
		"https://":                 "server must name a host",
		"https://u:p@api:6443":     "server must not carry a user name or password",
		"https://api:6443/?x=1":    "server must not have a query or a fragment",
		"https://api:6443/#frag":   "server must not have a query or a fragment",
		"https://api:6443/%zz/bad": "server must be a URL: https://host[:port]",
	} {
		d := credentialsData()
		d.Server = server
		assert.Equal(t, want, validateData("kubernetes", d)["server"], server)
	}
}

func TestValidateKubernetesCredentials_CertificatesArePEM(t *testing.T) {
	d := credentialsData()
	d.CAData = "not a certificate"
	d.ClientCertData = "-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"
	errs := validateData("kubernetes", d)
	assert.Contains(t, errs, "ca_data")
	assert.Contains(t, errs, "client_cert_data")
}

func TestValidateKubernetes_FieldsOfTheOtherModeAreRefused(t *testing.T) {
	d := credentialsData()
	d.KubeconfigPath = "~/.kube/config"
	d.ContextFilter = ptr("name ~ 'prod'")
	errs := validateData("kubernetes", d)
	assert.Equal(t, "kubeconfig_path is not used when auth_mode is credentials", errs["kubeconfig_path"])
	assert.Equal(t, "context_filter is not used when auth_mode is credentials", errs["context_filter"],
		"one connection is one cluster: there is nothing to filter")

	k := kubeconfigData("")
	k.Server, k.CAData, k.TLSServerName, k.ClientCertData = "https://x", "CA", "sni", "CERT"
	errs = validateData("kubernetes", k)
	for _, field := range []string{"server", "ca_data", "tls_server_name", "client_cert_data"} {
		assert.Equal(t, field+" is not used when auth_mode is kubeconfig", errs[field])
	}
}

func TestForeignSecrets(t *testing.T) {
	errs := foreignSecrets("kubernetes", credentialsData(), SecretInput{"kubeconfig": secret("apiVersion: v1"), "token": secret("t")})
	assert.Equal(t, map[string]string{"kubeconfig": "kubeconfig is not used when auth_mode is credentials"}, errs)

	errs = foreignSecrets("kubernetes", kubeconfigData(""), SecretInput{"token": secret("t"), "client_key_data": nil})
	assert.Equal(t, map[string]string{"token": "token is not used when auth_mode is kubeconfig"}, errs,
		"clearing a secret of the other mode is harmless")

	assert.Empty(t, foreignSecrets("clickhouse", nil, SecretInput{"password": secret("p")}))
}

func TestValidateClusterCredentials(t *testing.T) {
	for name, tc := range map[string]struct {
		cert string
		bag  secretBag
		want []string
	}{
		"token":                 {bag: secretBag{"token": "t"}},
		"certificate and key":   {cert: "CERT", bag: secretBag{"client_key_data": "k"}},
		"nothing":               {bag: secretBag{}, want: []string{"token"}},
		"certificate alone":     {cert: "CERT", bag: secretBag{}, want: []string{"client_key_data"}},
		"key alone":             {bag: secretBag{"client_key_data": "k"}, want: []string{"client_cert_data"}},
		"token and certificate": {cert: "CERT", bag: secretBag{"token": "t", "client_key_data": "k"}, want: []string{"token", "client_cert_data", "client_key_data"}},
		"token and key":         {bag: secretBag{"token": "t", "client_key_data": "k"}, want: []string{"token", "client_key_data"}},
	} {
		t.Run(name, func(t *testing.T) {
			errs := validateClusterCredentials(tc.cert, tc.bag)
			assert.ElementsMatch(t, tc.want, keysOf(errs))
		})
	}
}

func keysOf(m map[string]string) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestPatchData_ModeChangeDropsTheOldModeFields(t *testing.T) {
	stored := kubeconfigData("~/.kube/config")
	stored.ContextFilter = ptr("prod")
	stored.KubeconfigHash = "h"
	stored.MaxConcurrentRequests = ptr(4)

	in := credentialsData()
	out := patchData(stored, in, patch.Of("data.auth_mode", "data.server")).(*KubernetesData)
	assert.Equal(t, &KubernetesData{
		AuthMode:              KubernetesAuthCredentials,
		Server:                in.Server,
		MaxConcurrentRequests: ptr(4),
	}, out)

	same := patchData(credentialsData(), &KubernetesData{AuthMode: KubernetesAuthCredentials, Server: "https://new"},
		patch.Of("data.auth_mode", "data.server")).(*KubernetesData)
	assert.Equal(t, credentialsData().CAData, same.CAData, "within one mode the other fields stay")
	assert.Equal(t, "https://new", same.Server)
}

func TestCheckRetarget_KubernetesCredentials(t *testing.T) {
	conn := func(keys ...string) store.Connection { return connWithSecrets("kubernetes", keys...) }
	for name, change := range map[string]func(d *KubernetesData){
		"server":          func(d *KubernetesData) { d.Server = "https://evil:6443" },
		"ca_data":         func(d *KubernetesData) { d.CAData = "" },
		"tls_server_name": func(d *KubernetesData) { d.TLSServerName = "evil" },
	} {
		t.Run(name, func(t *testing.T) {
			after := credentialsData()
			change(after)
			r, errs := checkRetarget(conn("token"), credentialsData(), after, nil, false)
			assert.Nil(t, r)
			assert.Equal(t, FieldErrors{"token": "token must be supplied again: the destination changed (server, CA certificate or TLS server name)"}, errs)

			_, errs = checkRetarget(conn("client_key_data"), credentialsData(), after, nil, false)
			assert.Contains(t, errs, "client_key_data")

			_, errs = checkRetarget(conn("token"), credentialsData(), after, SecretInput{"token": secret("again")}, false)
			assert.Empty(t, errs)
		})
	}

	after := credentialsData()
	after.ClientCertData = "CERT"
	after.MaxConcurrentRequests = ptr(2)
	_, errs := checkRetarget(conn("token"), credentialsData(), after, nil, false)
	assert.Empty(t, errs, "the client certificate and the parallelism do not decide where the secrets go")

	_, errs = checkRetarget(conn("kubeconfig"), kubeconfigData(""), credentialsData(), SecretInput{"token": secret("t")}, false)
	assert.Empty(t, errs, "the stored kubeconfig is not sent anywhere by cluster credentials")

	_, errs = checkRetarget(conn("token"), credentialsData(), kubeconfigData(""), nil, false)
	assert.Empty(t, errs, "a kubeconfig carries its own destinations")

	moved := credentialsData()
	moved.Server = "https://new:6443"
	r, errs := checkRetarget(conn("token"), credentialsData(), moved, nil, true)
	require.NotNil(t, r)
	assert.Empty(t, errs)
	d := r.details(RetargetOnTest)
	assert.Equal(t, clusterAddress{Server: "https://api.prod.example:6443", TLSServerName: "api.internal"}, d["from"])
	assert.Equal(t, clusterAddress{Server: "https://new:6443", TLSServerName: "api.internal"}, d["to"])
	assert.Equal(t, false, d["ca_cert_changed"])
	assert.Equal(t, []string{"token"}, d["secrets"])
}
