package connections

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

type Data interface {
	dataKind() string
}

type ClickhouseData struct {
	Host           string  `json:"host"`
	Port           int     `json:"port"`
	User           string  `json:"user"`
	SSL            *bool   `json:"ssl"`
	Verify         *bool   `json:"verify"`
	CACert         *string `json:"ca_cert,omitempty"`
	ClientCert     *string `json:"client_cert,omitempty"`
	ServerHostName *string `json:"server_host_name,omitempty"`
}

type StarrocksData ClickhouseData

type DockerData struct {
	Address string `json:"address"`
}

const (
	KubernetesAuthCredentials = "credentials"
	KubernetesAuthKubeconfig  = "kubeconfig"
	KubernetesAuthInCluster   = "in_cluster"
)

type KubernetesData struct {
	AuthMode              string  `json:"auth_mode"`
	Server                string  `json:"server,omitempty"`
	CAData                string  `json:"ca_data,omitempty"`
	TLSServerName         string  `json:"tls_server_name,omitempty"`
	ClientCertData        string  `json:"client_cert_data,omitempty"`
	KubeconfigHash        string  `json:"kubeconfig_hash,omitempty"`
	KubeconfigPath        string  `json:"kubeconfig_path,omitempty"`
	ContextFilter         *string `json:"context_filter,omitempty"`
	MaxConcurrentRequests *int    `json:"max_concurrent_requests,omitempty"`
}

func (*ClickhouseData) dataKind() string { return "clickhouse" }
func (*StarrocksData) dataKind() string  { return "starrocks" }
func (*DockerData) dataKind() string     { return "docker" }
func (*KubernetesData) dataKind() string { return "kubernetes" }

func NewData(kind string) Data {
	switch kind {
	case "clickhouse":
		return &ClickhouseData{}
	case "starrocks":
		return &StarrocksData{}
	case "docker":
		return &DockerData{}
	case "kubernetes":
		return &KubernetesData{}
	default:
		return nil
	}
}

func dataIsNil(d Data) bool {
	switch v := d.(type) {
	case nil:
		return true
	case *ClickhouseData:
		return v == nil
	case *StarrocksData:
		return v == nil
	case *DockerData:
		return v == nil
	case *KubernetesData:
		return v == nil
	default:
		return false
	}
}

func validateData(kind string, d Data) FieldErrors {
	if dataIsNil(d) {
		return FieldErrors{"data": "data is required"}
	}
	if d.dataKind() != kind {
		return FieldErrors{"data": fmt.Sprintf("data is a %s configuration, not %s", d.dataKind(), kind)}
	}
	var errs FieldErrors
	switch v := d.(type) {
	case *ClickhouseData:
		errs = validateClickhouseStarrocksFields(*v)
	case *StarrocksData:
		errs = validateClickhouseStarrocksFields(ClickhouseData(*v))
	case *DockerData:
		errs = validateDockerFields(*v)
	case *KubernetesData:
		errs = validateKubernetesFields(*v)
	}
	if len(errs) > 0 {
		return errs
	}
	return nil
}

func encodeData(d Data) ([]byte, error) {
	encoded, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("connections: encode data: %w", err)
	}
	return encoded, nil
}

func decodeStoredData(kind string, raw []byte) (Data, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	d := NewData(kind)
	if d == nil {
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedKind, kind)
	}
	if err := json.Unmarshal(raw, d); err != nil {
		return nil, fmt.Errorf("connections: decode stored data: %w", err)
	}
	if k, ok := d.(*KubernetesData); ok && k.AuthMode == "" {
		k.AuthMode = KubernetesAuthKubeconfig
	}
	return d, nil
}

func kubernetesAuthMode(d Data) string {
	k, ok := d.(*KubernetesData)
	if !ok || k == nil {
		return ""
	}
	return k.AuthMode
}

func kubeconfigFromPath(d Data) bool {
	k, ok := d.(*KubernetesData)
	return ok && k != nil && k.AuthMode == KubernetesAuthKubeconfig && k.KubeconfigPath != ""
}

func withKubeconfigHash(d Data, bag secretBag) Data {
	k, ok := d.(*KubernetesData)
	if !ok || k == nil {
		return d
	}
	out := *k
	out.KubeconfigHash = ""
	if v := bag["kubeconfig"]; v != "" {
		sum := sha256.Sum256([]byte(v))
		out.KubeconfigHash = hex.EncodeToString(sum[:])
	}
	return &out
}
