package connections

import (
	"context"
	"fmt"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type Retarget uint8

const (
	RetargetNever Retarget = iota
	RetargetIfPermitted
)

const (
	RetargetOnUpdate = "update"
	RetargetOnTest   = "test"
)

type serverAddress struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	SSL            bool   `json:"ssl"`
	Verify         bool   `json:"verify"`
	ServerHostName string `json:"server_host_name"`
}

type clusterAddress struct {
	Server        string `json:"server"`
	TLSServerName string `json:"tls_server_name"`
}

type destination struct {
	address any
	caCert  string
}

func serverDestination(d ClickhouseData) destination {
	return destination{
		address: serverAddress{
			Host:           d.Host,
			Port:           d.Port,
			SSL:            d.SSL != nil && *d.SSL,
			Verify:         d.Verify != nil && *d.Verify,
			ServerHostName: deref(d.ServerHostName),
		},
		caCert: deref(d.CACert),
	}
}

func destinationOf(d Data) (destination, bool) {
	switch v := d.(type) {
	case *ClickhouseData:
		if v != nil {
			return serverDestination(*v), true
		}
	case *StarrocksData:
		if v != nil {
			return serverDestination(ClickhouseData(*v)), true
		}
	case *KubernetesData:
		if v != nil && v.AuthMode == KubernetesAuthCredentials {
			return destination{
				address: clusterAddress{Server: v.Server, TLSServerName: v.TLSServerName},
				caCert:  v.CAData,
			}, true
		}
	}
	return destination{}, false
}

type Retargeted struct {
	from, to destination
	reused   []string
}

func (r *Retargeted) details(operation string) map[string]any {
	return map[string]any{
		"operation":       operation,
		"from":            r.from.address,
		"to":              r.to.address,
		"ca_cert_changed": r.from.caCert != r.to.caCert,
		"secrets":         r.reused,
	}
}

func RecordRetarget(ctx context.Context, rec *audit.Recorder, w audit.Writer, u model.Principal, conn store.Connection, operation string, r *Retargeted) error {
	if r == nil {
		return nil
	}
	_, err := rec.Record(ctx, w, audit.Event{
		Action:   audit.ConnectionRetarget,
		Actor:    audit.ActorFrom(u),
		Target:   connectionTarget(conn),
		Details:  r.details(operation),
		Activity: operation == RetargetOnTest,
	})
	return err
}

func MayRetarget(ctx context.Context, s rbac.ConnectionRBACStore, u model.Principal, connectionID int64, rt Retarget) (bool, error) {
	if rt != RetargetIfPermitted {
		return false, nil
	}
	return mayRetarget(ctx, s, u, connectionID)
}

func mayRetarget(ctx context.Context, s rbac.ConnectionRBACStore, u model.Principal, connectionID int64) (bool, error) {
	perms, err := rbac.ConnectionPermissionsFor(ctx, s, u, connectionID)
	if err != nil {
		return false, err
	}
	return slices.Contains(perms, rbac.PermConnectionRetarget), nil
}

func retargetMessage(kind, key string) string {
	fields := "host, port, ssl, verify, CA certificate or server host name"
	if kind == "kubernetes" {
		fields = "server, CA certificate or TLS server name"
	}
	return fmt.Sprintf("%s must be supplied again: the destination changed (%s)", key, fields)
}

func checkRetarget(conn store.Connection, before, after Data, in SecretInput, permitted bool) (*Retargeted, FieldErrors) {
	to, ok := destinationOf(after)
	if !ok {
		return nil, nil
	}
	from, known := destinationOf(before)
	if known && from == to {
		return nil, nil
	}
	used := secretKeysFor(conn.Kind, after)
	stored, err := storedSecretKeys(conn.Secrets)
	if err != nil {
		stored = used
	}
	var reused []string
	for _, k := range stored {
		if _, supplied := in[k]; !supplied && slices.Contains(used, k) {
			reused = append(reused, k)
		}
	}
	if len(reused) == 0 {
		return nil, nil
	}
	slices.Sort(reused)
	if permitted {
		return &Retargeted{from: from, to: to, reused: reused}, nil
	}
	errs := FieldErrors{}
	for _, k := range reused {
		errs[k] = retargetMessage(conn.Kind, k)
	}
	return nil, errs
}
