package grpcapi

import (
	"slices"
	"strings"

	"google.golang.org/protobuf/types/known/timestamppb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/crypto"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/patch"
)

var kindsToProto = map[string]telescopev1.ConnectionKind{
	"clickhouse": telescopev1.ConnectionKind_CONNECTION_KIND_CLICKHOUSE,
	"starrocks":  telescopev1.ConnectionKind_CONNECTION_KIND_STARROCKS,
	"docker":     telescopev1.ConnectionKind_CONNECTION_KIND_DOCKER,
	"kubernetes": telescopev1.ConnectionKind_CONNECTION_KIND_KUBERNETES,
}

func kindToProto(kind string) telescopev1.ConnectionKind {
	return kindsToProto[kind]
}

var connectionSecretPaths = map[string]map[string]string{
	"clickhouse": {"password": "clickhouse.password", "client_cert_key": "clickhouse.client_cert_key"},
	"starrocks":  {"password": "starrocks.password", "client_cert_key": "starrocks.client_cert_key"},
	"kubernetes": {
		"kubeconfig":      "kubernetes.kubeconfig.content",
		"token":           "kubernetes.credentials.token",
		"client_key_data": "kubernetes.credentials.client_key_data",
	},
	"docker": {},
}

var connectionDataPaths = map[string]string{
	"host":                    "host",
	"port":                    "port",
	"user":                    "user",
	"ssl":                     "ssl",
	"verify":                  "verify",
	"ca_cert":                 "ca_cert",
	"client_cert":             "client_cert",
	"server_host_name":        "server_host_name",
	"password":                "password",
	"client_cert_key":         "client_cert_key",
	"address":                 "address",
	"auth_mode":               "auth",
	"server":                  "credentials.server",
	"ca_data":                 "credentials.ca_data",
	"tls_server_name":         "credentials.tls_server_name",
	"client_cert_data":        "credentials.client_cert_data",
	"token":                   "credentials.token",
	"client_key_data":         "credentials.client_key_data",
	"kubeconfig":              "kubeconfig.content",
	"kubeconfig_path":         "kubeconfig.path",
	"context_filter":          "kubeconfig.context_filter",
	"max_concurrent_requests": "max_concurrent_requests",
}

type kubernetesAuthBranch struct {
	mode   string
	fields map[string]string
}

var kubernetesAuthBranches = map[string]kubernetesAuthBranch{
	"credentials": {
		mode: connsdomain.KubernetesAuthCredentials,
		fields: map[string]string{
			"server":           "data.server",
			"ca_data":          "data.ca_data",
			"tls_server_name":  "data.tls_server_name",
			"client_cert_data": "data.client_cert_data",
			"token":            "secrets.token",
			"client_key_data":  "secrets.client_key_data",
		},
	},
	"kubeconfig": {
		mode: connsdomain.KubernetesAuthKubeconfig,
		fields: map[string]string{
			"path":           "data.kubeconfig_path",
			"context_filter": "data.context_filter",
			"content":        "secrets.kubeconfig",
		},
	},
	"in_cluster": {mode: connsdomain.KubernetesAuthInCluster},
}

func kubernetesPatchPaths(field string) []string {
	name, leaf, nested := strings.Cut(field, ".")
	branch, ok := kubernetesAuthBranches[name]
	if !ok {
		return []string{"data." + field}
	}
	out := []string{"data.auth_mode"}
	if nested {
		if p, ok := branch.fields[leaf]; ok {
			return append(out, p)
		}
		return append(out, "data."+leaf)
	}
	for _, p := range branch.fields {
		out = append(out, p)
	}
	slices.Sort(out[1:])
	return out
}

var connectionTopPaths = map[string]string{
	"name":        "name",
	"slug":        "slug",
	"description": "description",
	"kind":        "",
	"data":        "",
}

func connectionFieldPath(field, kind string) func(string) string {
	return func(key string) string {
		if p, ok := connectionTopPaths[key]; ok {
			if key == "kind" && kind != "" {
				return field + "." + kind
			}
			if p == "" {
				return field
			}
			return field + "." + p
		}
		if p, ok := connectionDataPaths[key]; ok && kind != "" {
			return field + "." + kind + "." + p
		}
		return key
	}
}

func toProtoConnection(c connsdomain.Connection) *telescopev1.Connection {
	out := &telescopev1.Connection{
		Slug:        c.Slug,
		Uid:         c.UID,
		Name:        c.Name,
		Description: c.Description,
		Kind:        kindToProto(c.Kind),
		Permissions: sortedPermissions(c.Permissions),
		Etag:        c.Etag,
		Manager:     managerOut(c.ManagedBy),
	}
	if !c.CreatedAt.IsZero() {
		out.CreateTime = timestamppb.New(c.CreatedAt)
	}
	if !c.UpdatedAt.IsZero() {
		out.UpdateTime = timestamppb.New(c.UpdatedAt)
	}
	for key, p := range c.Secrets {
		if !p.Set {
			continue
		}
		if out.SecretStates == nil {
			out.SecretStates = map[string]*telescopev1.SecretState{}
		}
		state := &telescopev1.SecretState{Revision: p.Revision}
		if p.ChangedAt != nil {
			state.ChangeTime = timestamppb.New(*p.ChangedAt)
		}
		out.SecretStates[key] = state
	}
	set := func(key string) bool { return c.Secrets[key].Set }
	switch d := c.Data.(type) {
	case *connsdomain.ClickhouseData:
		out.Config = &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
			Host:             d.Host,
			Port:             int32(d.Port),
			User:             d.User,
			Ssl:              d.SSL,
			Verify:           d.Verify,
			CaCert:           d.CACert,
			ClientCert:       d.ClientCert,
			ServerHostName:   d.ServerHostName,
			PasswordSet:      set("password"),
			ClientCertKeySet: set("client_cert_key"),
		}}
	case *connsdomain.StarrocksData:
		out.Config = &telescopev1.Connection_Starrocks{Starrocks: &telescopev1.StarRocksConnection{
			Host:             d.Host,
			Port:             int32(d.Port),
			User:             d.User,
			Ssl:              d.SSL,
			Verify:           d.Verify,
			CaCert:           d.CACert,
			ClientCert:       d.ClientCert,
			ServerHostName:   d.ServerHostName,
			PasswordSet:      set("password"),
			ClientCertKeySet: set("client_cert_key"),
		}}
	case *connsdomain.DockerData:
		out.Config = &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: d.Address}}
	case *connsdomain.KubernetesData:
		k := &telescopev1.KubernetesConnection{}
		switch d.AuthMode {
		case connsdomain.KubernetesAuthInCluster:
			k.Auth = &telescopev1.KubernetesConnection_InCluster{InCluster: &telescopev1.KubernetesInCluster{}}
		case connsdomain.KubernetesAuthCredentials:
			k.Auth = &telescopev1.KubernetesConnection_Credentials{Credentials: &telescopev1.KubernetesCredentials{
				Server:           d.Server,
				CaData:           d.CAData,
				TlsServerName:    d.TLSServerName,
				ClientCertData:   d.ClientCertData,
				TokenSet:         set("token"),
				ClientKeyDataSet: set("client_key_data"),
			}}
		default:
			k.Auth = &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{
				Path:          d.KubeconfigPath,
				ContextFilter: d.ContextFilter,
				ContentSet:    set("kubeconfig"),
			}}
		}
		if d.MaxConcurrentRequests != nil {
			n := int32(*d.MaxConcurrentRequests)
			k.MaxConcurrentRequests = &n
		}
		out.Config = &telescopev1.Connection_Kubernetes{Kubernetes: k}
	}
	return out
}

func connectionPatchMask(m mask) patch.Mask {
	var paths []string
	for _, p := range m {
		kind, field, nested := strings.Cut(p, ".")
		if _, isKind := connectionSecretPaths[kind]; !isKind {
			paths = append(paths, p)
			continue
		}
		if !nested {
			paths = append(paths, "data", "secrets")
			continue
		}
		if kind == "kubernetes" {
			paths = append(paths, kubernetesPatchPaths(field)...)
			continue
		}
		if _, secret := connectionSecretPaths[kind][field]; secret {
			paths = append(paths, "secrets."+field)
			continue
		}
		paths = append(paths, "data."+field)
	}
	return patch.Of(paths...)
}

func connectionKindOf(c *telescopev1.Connection) string {
	switch c.GetConfig().(type) {
	case *telescopev1.Connection_Clickhouse:
		return "clickhouse"
	case *telescopev1.Connection_Starrocks:
		return "starrocks"
	case *telescopev1.Connection_Docker:
		return "docker"
	case *telescopev1.Connection_Kubernetes:
		return "kubernetes"
	}
	return ""
}

func secretInput(kind string, values map[string]string, touched func(path string) bool) connsdomain.SecretInput {
	out := connsdomain.SecretInput{}
	for key, path := range connectionSecretPaths[kind] {
		if touched == nil && values[key] == "" || touched != nil && !touched(path) {
			continue
		}
		s := crypto.NewSecretString(values[key])
		out[key] = &s
	}
	return out
}

func fromProtoConnection(c *telescopev1.Connection, touched func(path string) bool) connsdomain.Input {
	if c == nil {
		c = &telescopev1.Connection{}
	}
	kind := connectionKindOf(c)
	in := connsdomain.Input{
		Kind:        kind,
		Slug:        c.GetSlug(),
		Name:        c.GetName(),
		Description: c.GetDescription(),
		ManagedBy:   managerSent(c, touched),
	}
	var secrets map[string]string
	switch cfg := c.GetConfig().(type) {
	case *telescopev1.Connection_Clickhouse:
		d := cfg.Clickhouse
		if d == nil {
			d = &telescopev1.ClickHouseConnection{}
		}
		in.Data = &connsdomain.ClickhouseData{
			Host:           d.GetHost(),
			Port:           int(d.GetPort()),
			User:           d.GetUser(),
			SSL:            d.Ssl,
			Verify:         d.Verify,
			CACert:         d.CaCert,
			ClientCert:     d.ClientCert,
			ServerHostName: d.ServerHostName,
		}
		secrets = map[string]string{"password": d.GetPassword(), "client_cert_key": d.GetClientCertKey()}
	case *telescopev1.Connection_Starrocks:
		d := cfg.Starrocks
		if d == nil {
			d = &telescopev1.StarRocksConnection{}
		}
		in.Data = &connsdomain.StarrocksData{
			Host:           d.GetHost(),
			Port:           int(d.GetPort()),
			User:           d.GetUser(),
			SSL:            d.Ssl,
			Verify:         d.Verify,
			CACert:         d.CaCert,
			ClientCert:     d.ClientCert,
			ServerHostName: d.ServerHostName,
		}
		secrets = map[string]string{"password": d.GetPassword(), "client_cert_key": d.GetClientCertKey()}
	case *telescopev1.Connection_Docker:
		in.Data = &connsdomain.DockerData{Address: cfg.Docker.GetAddress()}
	case *telescopev1.Connection_Kubernetes:
		d := cfg.Kubernetes
		if d == nil {
			d = &telescopev1.KubernetesConnection{}
		}
		k := &connsdomain.KubernetesData{}
		if d.MaxConcurrentRequests != nil {
			n := int(*d.MaxConcurrentRequests)
			k.MaxConcurrentRequests = &n
		}
		switch d.GetAuth().(type) {
		case *telescopev1.KubernetesConnection_Credentials:
			c := d.GetCredentials()
			k.AuthMode = connsdomain.KubernetesAuthCredentials
			k.Server = c.GetServer()
			k.CAData = c.GetCaData()
			k.TLSServerName = c.GetTlsServerName()
			k.ClientCertData = c.GetClientCertData()
			secrets = map[string]string{"token": c.GetToken(), "client_key_data": c.GetClientKeyData()}
		case *telescopev1.KubernetesConnection_Kubeconfig:
			c := d.GetKubeconfig()
			k.AuthMode = connsdomain.KubernetesAuthKubeconfig
			if c != nil {
				k.KubeconfigPath = c.GetPath()
				k.ContextFilter = c.ContextFilter
			}
			secrets = map[string]string{"kubeconfig": c.GetContent()}
		case *telescopev1.KubernetesConnection_InCluster:
			k.AuthMode = connsdomain.KubernetesAuthInCluster
		}
		in.Data = k
	}
	in.Secrets = secretInput(kind, secrets, touched)
	return in
}
