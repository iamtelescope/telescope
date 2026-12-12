package connections

import (
	"maps"

	"github.com/iamtelescope/telescope/internal/domain/patch"
	"github.com/iamtelescope/telescope/internal/store"
)

func applyPatch(existing store.Connection, stored Data, in Input, m patch.Mask) (Input, FieldErrors) {
	out := Input{Kind: existing.Kind, Slug: existing.Slug, Name: existing.Name, Description: existing.Description, Data: stored}
	if out.Data == nil {
		out.Data = NewData(existing.Kind)
	}
	patch.Set(m, "name", &out.Name, in.Name)
	patch.Set(m, "description", &out.Description, in.Description)
	if in.Kind != "" && in.Kind != existing.Kind {
		return Input{}, FieldErrors{"kind": "the kind of a connection is set when it is created and cannot change from " + existing.Kind}
	}
	switch {
	case m.Has("data"):
		out.Data = in.Data
	case m.Under("data") && in.Data != nil:
		out.Data = patchData(out.Data, in.Data, m)
	}
	if m.IsAll() {
		out.Secrets = maps.Clone(in.Secrets)
	} else {
		out.Secrets = SecretInput{}
		for key, v := range in.Secrets {
			if m.Has("secrets." + key) {
				out.Secrets[key] = v
			}
		}
	}
	return out, nil
}

func patchData(cur, in Data, m patch.Mask) Data {
	switch c := cur.(type) {
	case *ClickhouseData:
		src, ok := in.(*ClickhouseData)
		if !ok {
			return cur
		}
		out := patchServer(*c, *src, m)
		return &out
	case *StarrocksData:
		src, ok := in.(*StarrocksData)
		if !ok {
			return cur
		}
		out := StarrocksData(patchServer(ClickhouseData(*c), ClickhouseData(*src), m))
		return &out
	case *DockerData:
		src, ok := in.(*DockerData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.address", &out.Address, src.Address)
		return &out
	case *KubernetesData:
		src, ok := in.(*KubernetesData)
		if !ok {
			return cur
		}
		out := *c
		patch.Set(m, "data.auth_mode", &out.AuthMode, src.AuthMode)
		if out.AuthMode != c.AuthMode {
			out = KubernetesData{AuthMode: out.AuthMode, MaxConcurrentRequests: c.MaxConcurrentRequests}
		}
		patch.Set(m, "data.server", &out.Server, src.Server)
		patch.Set(m, "data.ca_data", &out.CAData, src.CAData)
		patch.Set(m, "data.tls_server_name", &out.TLSServerName, src.TLSServerName)
		patch.Set(m, "data.client_cert_data", &out.ClientCertData, src.ClientCertData)
		patch.Set(m, "data.kubeconfig_path", &out.KubeconfigPath, src.KubeconfigPath)
		patch.Set(m, "data.context_filter", &out.ContextFilter, src.ContextFilter)
		patch.Set(m, "data.max_concurrent_requests", &out.MaxConcurrentRequests, src.MaxConcurrentRequests)
		return &out
	}
	return cur
}

func patchServer(out, src ClickhouseData, m patch.Mask) ClickhouseData {
	patch.Set(m, "data.host", &out.Host, src.Host)
	patch.Set(m, "data.port", &out.Port, src.Port)
	patch.Set(m, "data.user", &out.User, src.User)
	patch.Set(m, "data.ssl", &out.SSL, src.SSL)
	patch.Set(m, "data.verify", &out.Verify, src.Verify)
	patch.Set(m, "data.ca_cert", &out.CACert, src.CACert)
	patch.Set(m, "data.client_cert", &out.ClientCert, src.ClientCert)
	patch.Set(m, "data.server_host_name", &out.ServerHostName, src.ServerHostName)
	return out
}
