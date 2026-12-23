package grpcapi

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	connsdomain "github.com/iamtelescope/telescope/internal/domain/connections"
	sourcesdomain "github.com/iamtelescope/telescope/internal/domain/sources"
)

func ptr[T any](v T) *T { return &v }

var changed = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func connectionsByKind() map[string]connsdomain.Connection {
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	base := func(kind string, data connsdomain.Data, secrets connsdomain.PresenceMap) connsdomain.Connection {
		return connsdomain.Connection{
			UID: "6f1c7c8e-0000-4000-8000-000000000001", Kind: kind, Slug: kind + "-1", Name: "Prod " + kind,
			Description: "d", Data: data, Secrets: secrets, CreatedAt: created, UpdatedAt: created.Add(time.Hour),
		}
	}
	sql := connsdomain.ClickhouseData{
		Host: "ch", Port: 9440, User: "u", SSL: ptr(true), Verify: ptr(false),
		CACert: ptr("ca"), ClientCert: ptr("cert"), ServerHostName: ptr("ch.internal"),
	}
	starrocks := connsdomain.StarrocksData(sql)
	return map[string]connsdomain.Connection{
		"clickhouse": base("clickhouse", &sql, connsdomain.PresenceMap{"password": {Set: true}, "client_cert_key": {}}),
		"starrocks":  base("starrocks", &starrocks, connsdomain.PresenceMap{"password": {}, "client_cert_key": {Set: true}}),
		"docker":     base("docker", &connsdomain.DockerData{Address: "unix:///var/run/docker.sock"}, connsdomain.PresenceMap{}),
		"kubernetes": base("kubernetes", &connsdomain.KubernetesData{
			AuthMode:              connsdomain.KubernetesAuthKubeconfig,
			ContextFilter:         ptr("name ~ 'prod'"),
			MaxConcurrentRequests: ptr(7),
		}, connsdomain.PresenceMap{"kubeconfig": {Set: true, Revision: "r1", ChangedAt: &changed}, "token": {}, "client_key_data": {}}),
		"kubernetes-path": base("kubernetes", &connsdomain.KubernetesData{
			AuthMode: connsdomain.KubernetesAuthKubeconfig, KubeconfigPath: "~/.kube/config",
		}, connsdomain.PresenceMap{"kubeconfig": {}, "token": {}, "client_key_data": {}}),
		"kubernetes-credentials": base("kubernetes", &connsdomain.KubernetesData{
			AuthMode: connsdomain.KubernetesAuthCredentials, Server: "https://api:6443", CAData: "CA",
			TLSServerName: "api.internal", ClientCertData: "CERT", MaxConcurrentRequests: ptr(3),
		}, connsdomain.PresenceMap{"kubeconfig": {}, "token": {}, "client_key_data": {Set: true}}),
		"kubernetes-in-cluster": base("kubernetes", &connsdomain.KubernetesData{
			AuthMode: connsdomain.KubernetesAuthInCluster, MaxConcurrentRequests: ptr(5),
		}, connsdomain.PresenceMap{"kubeconfig": {}, "token": {}, "client_key_data": {}}),
	}
}

func TestConnectionConvert_SecretStatesNameOnlyTheSetSecrets(t *testing.T) {
	p := toProtoConnection(connectionsByKind()["kubernetes"])
	require.Len(t, p.GetSecretStates(), 1)
	state := p.GetSecretStates()["kubeconfig"]
	assert.Equal(t, "r1", state.GetRevision())
	assert.True(t, changed.Equal(state.GetChangeTime().AsTime()))

	legacy := toProtoConnection(connectionsByKind()["clickhouse"]).GetSecretStates()
	require.Len(t, legacy, 1)
	assert.Contains(t, legacy, "password")
	assert.Nil(t, legacy["password"].GetChangeTime(), "no time without a revision")
	assert.Empty(t, toProtoConnection(connectionsByKind()["docker"]).GetSecretStates())
}

func TestConnectionConvert_RoundTripsEveryKind(t *testing.T) {
	for name, c := range connectionsByKind() {
		kind := c.Kind
		t.Run(name, func(t *testing.T) {
			p := toProtoConnection(c)
			assert.Equal(t, kindToProto(kind), p.GetKind())
			assert.Equal(t, c.UID, p.GetUid())
			assert.True(t, c.CreatedAt.Equal(p.GetCreateTime().AsTime()))
			assert.True(t, c.UpdatedAt.Equal(p.GetUpdateTime().AsTime()))

			in := fromProtoConnection(p, nil)
			assert.Equal(t, kind, in.Kind)
			assert.Equal(t, c.Slug, in.Slug)
			assert.Equal(t, c.Name, in.Name)
			assert.Equal(t, c.Description, in.Description)
			assert.Equal(t, c.Data, in.Data)
			assert.Empty(t, p.GetKubernetes().GetKubeconfig().GetKubeconfigHash(), "no hash of a secret goes out")
			assert.Empty(t, in.Secrets, "a response carries no secret, so nothing is sent back")
		})
	}
}

func TestConnectionConvert_SecretsNeverLeaveAndPresenceShows(t *testing.T) {
	conns := connectionsByKind()
	ch := toProtoConnection(conns["clickhouse"]).GetClickhouse()
	assert.True(t, ch.GetPasswordSet())
	assert.False(t, ch.GetClientCertKeySet())
	sr := toProtoConnection(conns["starrocks"]).GetStarrocks()
	assert.False(t, sr.GetPasswordSet())
	assert.True(t, sr.GetClientCertKeySet())
	assert.True(t, toProtoConnection(conns["kubernetes"]).GetKubernetes().GetKubeconfig().GetContentSet())
	creds := toProtoConnection(conns["kubernetes-credentials"]).GetKubernetes().GetCredentials()
	assert.False(t, creds.GetTokenSet())
	assert.True(t, creds.GetClientKeyDataSet())
	assert.NotNil(t, toProtoConnection(conns["kubernetes-in-cluster"]).GetKubernetes().GetInCluster())

	for kind, c := range conns {
		raw := prototext.Format(toProtoConnection(c))
		for _, field := range []string{"password", "client_cert_key", "kubeconfig", "token", "client_key_data"} {
			assert.NotRegexp(t, `\b`+field+`:\s*"`, raw, "%s: a secret value must never be in a response", kind)
		}
	}
}

func TestConnectionConvert_SecretsOnCreate(t *testing.T) {
	p := &telescopev1.Connection{Name: "x", Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
		Password: "hunter2",
	}}}
	in := fromProtoConnection(p, nil)
	require.Contains(t, in.Secrets, "password")
	assert.Equal(t, "hunter2", in.Secrets["password"].RevealString())
	assert.NotContains(t, in.Secrets, "client_cert_key", "an empty secret on create is simply not set")
}

func TestConnectionConvert_SecretsFollowTheMask(t *testing.T) {
	p := &telescopev1.Connection{Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
		Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{}},
	}}}
	in := fromProtoConnection(p, mask{"kubernetes.kubeconfig"}.covers)
	require.Contains(t, in.Secrets, "kubeconfig", "a secret in the mask is sent, empty means clear")
	assert.True(t, in.Secrets["kubeconfig"].IsEmpty())
	assert.NotContains(t, in.Secrets, "token", "a secret of the other branch is not touched")

	in = fromProtoConnection(p, mask{"name"}.covers)
	assert.NotContains(t, in.Secrets, "kubeconfig", "a secret outside the mask is kept")

	c := &telescopev1.Connection{Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
		Auth: &telescopev1.KubernetesConnection_Credentials{Credentials: &telescopev1.KubernetesCredentials{Token: "t"}},
	}}}
	in = fromProtoConnection(c, mask{"kubernetes.credentials.token"}.covers)
	require.Contains(t, in.Secrets, "token")
	assert.Equal(t, "t", in.Secrets["token"].RevealString())
	assert.NotContains(t, in.Secrets, "client_key_data")
}

func TestConnectionPatchMask_KubernetesBranches(t *testing.T) {
	assert.Equal(t, []string{"data.max_concurrent_requests"},
		connectionPatchMask(mask{"kubernetes.max_concurrent_requests"}).Paths())
	assert.Equal(t, []string{"data.auth_mode", "data.server"},
		connectionPatchMask(mask{"kubernetes.credentials.server"}).Paths())
	assert.Equal(t, []string{"data.auth_mode", "secrets.token"},
		connectionPatchMask(mask{"kubernetes.credentials.token"}).Paths())
	assert.ElementsMatch(t, []string{"data.auth_mode", "data.server", "data.ca_data", "data.tls_server_name",
		"data.client_cert_data", "secrets.token", "secrets.client_key_data"},
		connectionPatchMask(mask{"kubernetes.credentials"}).Paths())
	assert.ElementsMatch(t, []string{"data.auth_mode", "data.kubeconfig_path", "data.context_filter", "secrets.kubeconfig"},
		connectionPatchMask(mask{"kubernetes.kubeconfig"}).Paths())
	assert.Equal(t, []string{"data.auth_mode", "secrets.kubeconfig"},
		connectionPatchMask(mask{"kubernetes.kubeconfig.content"}).Paths())
	assert.Equal(t, []string{"data.auth_mode", "data.kubeconfig_path"},
		connectionPatchMask(mask{"kubernetes.kubeconfig.path"}).Paths())
	assert.Equal(t, []string{"data.auth_mode"},
		connectionPatchMask(mask{"kubernetes.in_cluster"}).Paths())
}

func sourcesByKind() map[string]sourcesdomain.Source {
	created := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	base := func(kind string, data sourcesdomain.Data) sourcesdomain.Source {
		return sourcesdomain.Source{
			UID: "6f1c7c8e-0000-4000-8000-000000000002", Kind: kind, Slug: kind + "-logs", Name: "Logs",
			Description: "d", TimeColumn: "ts", DateColumn: "dt", SeverityColumn: "level",
			Columns: []sourcesdomain.Column{
				{Name: "ts", DisplayName: "Time", Type: "DateTime64", Autocomplete: true, Suggest: true, GroupBy: false, Values: []string{}},
				{Name: "level", Type: "String", JSONString: true, GroupBy: true, Values: []string{"info", "error"}},
			},
			DefaultChosenColumns: []string{"ts", "level"},
			ExecuteQueryOnOpen:   true,
			SupportRawQuery:      kind == "clickhouse",
			Connection:           &sourcesdomain.ConnectionRef{Slug: kind + "-1", Name: "Prod"},
			Data:                 data,
			CreatedAt:            created,
			UpdatedAt:            created,
		}
	}
	agent := func(kind string, data sourcesdomain.Data) sourcesdomain.Source {
		s := base(kind, data)
		s.TimeColumn, s.DateColumn, s.SeverityColumn = "time", "", "severity"
		s.Columns = []sourcesdomain.Column{{Name: "time", Type: "datetime", Values: []string{}}, {Name: "body", Type: "json", Values: []string{}}}
		s.DefaultChosenColumns = []string{"body"}
		s.SeverityRules = &sourcesdomain.SeverityRules{
			Extract: []sourcesdomain.SeverityExtractRule{
				{Type: "json", Path: []string{"log", "level"}},
				{Type: "regex", Pattern: `level=(\w+)`, Group: 1, CaseInsensitive: true},
			},
			Remap: []sourcesdomain.SeverityRemapRule{{Pattern: "^warn", Value: "warning", CaseInsensitive: true}},
		}
		return s
	}
	return map[string]sourcesdomain.Source{
		"clickhouse": base("clickhouse", &sourcesdomain.ClickhouseData{Database: "db", Table: "logs", Settings: "max_threads = 4"}),
		"starrocks":  base("starrocks", &sourcesdomain.StarrocksData{Catalog: "c", Database: "db", Table: "logs", Settings: "x=1"}),
		"docker":     agent("docker", &sourcesdomain.DockerData{}),
		"kubernetes": agent("kubernetes", &sourcesdomain.KubernetesData{
			Namespace: "ns", NamespaceLabelSelector: "a=b", NamespaceFieldSelector: "c=d",
			PodLabelSelector: "app=x", PodFieldSelector: "status.phase=Running", MaxStreams: 30,
		}),
	}
}

func TestSourceConvert_RoundTripsEveryKind(t *testing.T) {
	for kind, s := range sourcesByKind() {
		t.Run(kind, func(t *testing.T) {
			p := toProtoSource(s)
			assert.Equal(t, kindToProto(kind), p.GetKind())
			assert.Equal(t, s.Connection.Slug, p.GetConnection())
			assert.Equal(t, s.SupportRawQuery, p.GetSupportRawQuery())
			assert.Len(t, p.GetColumns(), len(s.Columns), "every kind shows the columns it works with")

			in := fromProtoSource(p, &s)
			assert.Equal(t, kind, in.Kind)
			assert.Equal(t, s.Slug, in.Slug)
			assert.Equal(t, s.Name, in.Name)
			assert.Equal(t, s.Description, in.Description)
			assert.Equal(t, s.Columns, in.Columns)
			assert.Equal(t, s.SeverityRules, in.SeverityRules)
			assert.Equal(t, s.DefaultChosenColumns, in.DefaultChosenColumns)
			assert.Equal(t, s.ExecuteQueryOnOpen, *in.ExecuteQueryOnOpen)
			assert.Equal(t, s.Connection.Slug, in.Connection)
			assert.Equal(t, s.Data, in.Data)

			again := sourcesdomain.Source{
				UID: s.UID, Kind: in.Kind, Slug: in.Slug, Name: in.Name, Description: in.Description,
				TimeColumn: in.TimeColumn, DateColumn: in.DateColumn, SeverityColumn: *in.SeverityColumn,
				SeverityRules: in.SeverityRules, Columns: in.Columns, DefaultChosenColumns: in.DefaultChosenColumns,
				ExecuteQueryOnOpen: *in.ExecuteQueryOnOpen, SupportRawQuery: s.SupportRawQuery,
				Connection: &sourcesdomain.ConnectionRef{Slug: in.Connection}, Data: in.Data,
				CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
			}
			assert.Equal(t, s.TimeColumn, in.TimeColumn)
			assert.Equal(t, s.DateColumn, in.DateColumn)
			assert.Equal(t, s.SeverityColumn, *in.SeverityColumn)
			assert.True(t, proto.Equal(p, toProtoSource(again)), "proto -> domain -> proto is the same message")
		})
	}
}

func TestSourceConvert_ColumnsAreSetOnlyWhereTheyCanBe(t *testing.T) {
	sql := toProtoSource(sourcesByKind()["clickhouse"])
	sql.Columns = nil
	assert.Len(t, fromProtoSource(sql, nil).Columns, 2, "SQL columns come from the branch")

	stored := sourcesByKind()["docker"]
	stored.TimeColumn, stored.DateColumn, stored.SeverityColumn = "ts", "day", "level"
	docker := toProtoSource(stored)
	created := fromProtoSource(docker, nil)
	assert.Nil(t, created.Columns,
		"on create the output-only columns of a docker source are ignored; the domain sets them")
	assert.Empty(t, created.TimeColumn)

	updated := fromProtoSource(docker, &stored)
	assert.Len(t, updated.Columns, 2, "on update the stored columns are kept")
	assert.Equal(t, "ts", updated.TimeColumn, "and so is every field the proto of this kind does not carry")
	assert.Equal(t, "day", updated.DateColumn)
	assert.Equal(t, "level", *updated.SeverityColumn)
}

func TestSourceConvert_UnreadableConnectionIsEmpty(t *testing.T) {
	s := sourcesByKind()["clickhouse"]
	s.Connection = nil
	assert.Empty(t, toProtoSource(s).GetConnection())
}

func TestFieldPaths_EveryDomainKeyHasAPath(t *testing.T) {
	connectionKeys := []string{
		"name", "slug", "description", "kind", "data",
		"host", "port", "user", "ssl", "verify", "ca_cert", "client_cert", "server_host_name",
		"password", "client_cert_key", "address",
		"kubeconfig", "kubeconfig_path", "context_filter", "max_concurrent_requests",
		"auth_mode", "server", "ca_data", "tls_server_name", "client_cert_data", "token", "client_key_data",
	}
	for _, kind := range []string{"clickhouse", "starrocks", "docker", "kubernetes"} {
		path := connectionFieldPath("connection", kind)
		for _, key := range connectionKeys {
			assert.True(t, strings.HasPrefix(path(key), "connection"), "connection key %q has no path", key)
		}
	}
	assert.Equal(t, "connection.clickhouse.host", connectionFieldPath("connection", "clickhouse")("host"))
	assert.Equal(t, "connection", connectionFieldPath("connection", "")("kind"))
	k8s := connectionFieldPath("connection", "kubernetes")
	assert.Equal(t, "connection.kubernetes.credentials.server", k8s("server"))
	assert.Equal(t, "connection.kubernetes.credentials.token", k8s("token"))
	assert.Equal(t, "connection.kubernetes.kubeconfig.content", k8s("kubeconfig"))
	assert.Equal(t, "connection.kubernetes.kubeconfig.path", k8s("kubeconfig_path"))
	assert.Equal(t, "connection.kubernetes.auth", k8s("auth_mode"))

	sourceKeys := []string{
		"name", "slug", "description", "kind", "data", "connection", "columns", "time_column", "date_column",
		"severity_column", "severity_rules", "default_chosen_columns", "execute_query_on_open",
	}
	path := sourceFieldPath("source", "clickhouse")
	for _, key := range sourceKeys {
		assert.True(t, strings.HasPrefix(path(key), "source"), "source key %q has no path", key)
	}
	assert.Equal(t, "source.clickhouse", path("data"))
	assert.Equal(t, "source.clickhouse.time_column", path("time_column"))
	assert.Equal(t, "source.name", path("name"))
	assert.Equal(t, "source.docker.severity_rules", sourceFieldPath("source", "docker")("severity_rules"))

	for key := range listingFieldPaths {
		assert.NotEmpty(t, listingFieldPaths[key])
	}
}

func TestConvert_MissingObjectIsEmpty(t *testing.T) {
	assert.NotPanics(t, func() {
		in := fromProtoSource(nil, nil)
		assert.Empty(t, in.Kind)
		assert.Empty(t, in.Name)
	})
	assert.NotPanics(t, func() {
		in := fromProtoConnection(nil, nil)
		assert.Empty(t, in.Kind)
	})
	assert.NotPanics(t, func() {
		in := fromProtoConnection(&telescopev1.Connection{Config: &telescopev1.Connection_Kubernetes{}}, nil)
		assert.Equal(t, "kubernetes", in.Kind)
	})
}
