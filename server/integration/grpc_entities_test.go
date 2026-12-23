package integration

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/domain/connections"
	"github.com/iamtelescope/telescope/internal/domain/filtering/filteringtest"
	"github.com/iamtelescope/telescope/internal/domain/sources"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

type grpcClients struct {
	conns   telescopev1.ConnectionServiceClient
	sources telescopev1.SourceServiceClient
}

func newGRPCClients(t *testing.T, s store.Store) grpcClients {
	g := testutil.NewGRPC(t, s)
	return grpcClients{
		conns:   telescopev1.NewConnectionServiceClient(g.Conn),
		sources: telescopev1.NewSourceServiceClient(g.Conn),
	}
}

func grpcManager(t *testing.T, s store.Store) (store.User, context.Context) {
	t.Helper()
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	require.NoError(t, s.GrantGlobalRoleToUser(context.Background(), u.ID, rbac.RoleGlobalConnectionManager))
	require.NoError(t, s.GrantGlobalRoleToUser(context.Background(), u.ID, rbac.RoleGlobalSourceManager))
	return u, testutil.WithBearer(context.Background(), issueToken(t, s, u.ID, store.APITokenModeFull, nil))
}

func grpcNobody(t *testing.T, s store.Store) (store.User, context.Context) {
	t.Helper()
	u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	return u, testutil.WithBearer(context.Background(), issueToken(t, s, u.ID, store.APITokenModeFull, nil))
}

func boolp(v bool) *bool { return &v }

func clickhouseConnection(slug, name string) *telescopev1.Connection {
	return &telescopev1.Connection{
		Slug: slug,
		Name: name,
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
			Host: "ch.internal", Port: 9440, User: "reader", Ssl: boolp(true), Verify: boolp(true),
			Password: "hunter2",
		}},
	}
}

func clickhouseSource(slug, name, connection string) *telescopev1.Source {
	return &telescopev1.Source{
		Slug:       slug,
		Name:       name,
		Connection: connection,
		Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
			Database: "logs", Table: "events",
			Columns: []*telescopev1.Column{
				{Name: "ts", Type: "DateTime64(3)"},
				{Name: "body", Type: "String", Suggest: true, Description: "The log line"},
			},
			TimeColumn:           "ts",
			DefaultChosenColumns: []string{"ts", "body"},
		}},
	}
}

func dropConnection(t *testing.T, c grpcClients, ctx context.Context, slug string) {
	t.Cleanup(func() {
		_, _ = c.conns.DeleteConnection(ctx, &telescopev1.DeleteConnectionRequest{Slug: slug, IgnoreManager: true})
	})
}

func dropSource(t *testing.T, c grpcClients, ctx context.Context, slug string) {
	t.Cleanup(func() {
		_, _ = c.sources.DeleteSource(ctx, &telescopev1.DeleteSourceRequest{Slug: slug, IgnoreManager: true})
	})
}

func violations(t *testing.T, err error) map[string]string {
	t.Helper()
	st := status.Convert(err)
	require.Equal(t, codes.InvalidArgument, st.Code(), "%v", err)
	out := map[string]string{}
	for _, d := range st.Details() {
		if br, ok := d.(*errdetails.BadRequest); ok {
			for _, v := range br.FieldViolations {
				out[v.Field] = v.Description
			}
		}
	}
	return out
}

func errorInfo(err error) *errdetails.ErrorInfo {
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info
		}
	}
	return nil
}

func TestGRPCConnections_Lifecycle(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, slug)

	created, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Prod ClickHouse")})
	require.NoError(t, err)
	assert.Equal(t, slug, created.GetSlug())
	assert.NotEmpty(t, created.GetUid())
	assert.Equal(t, telescopev1.ConnectionKind_CONNECTION_KIND_CLICKHOUSE, created.GetKind())
	assert.NotNil(t, created.GetCreateTime())
	ch := created.GetClickhouse()
	assert.Equal(t, "ch.internal", ch.GetHost())
	assert.True(t, ch.GetPasswordSet())
	assert.Empty(t, ch.GetPassword(), "a secret never comes back")

	got, err := c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
	assert.Equal(t, created.GetUid(), got.GetUid())

	list, err := c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{Filter: bySlug(slug)})
	require.NoError(t, err)
	require.Len(t, list.GetConnections(), 1)
	assert.Equal(t, int32(1), list.GetTotalSize())
	assert.Equal(t, "ch.internal", list.GetConnections()[0].GetClickhouse().GetHost(), "a list item is the full object")

	updated, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{
			Slug: slug, Name: "Renamed", Description: "not in the mask",
			Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Host: "ignored", User: "writer"}},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name", "clickhouse.user"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Renamed", updated.GetName())
	assert.Empty(t, updated.GetDescription())
	assert.Equal(t, "ch.internal", updated.GetClickhouse().GetHost())
	assert.Equal(t, "writer", updated.GetClickhouse().GetUser())
	assert.True(t, updated.GetClickhouse().GetPasswordSet(), "a secret outside the mask is kept")

	cleared, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: slug},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.password"}},
	})
	require.NoError(t, err)
	assert.False(t, cleared.GetClickhouse().GetPasswordSet(), "a secret in the mask sent empty is cleared")

	_, err = c.conns.DeleteConnection(ctx, &telescopev1.DeleteConnectionRequest{Slug: slug})
	require.NoError(t, err)
	_, err = c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCConnections_SecretsShowARevisionNeverAHash(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "k8s")
	dropConnection(t, c, ctx, slug)

	created, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: slug, Name: "Clusters",
		Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{
				Content: "apiVersion: v1", KubeconfigHash: "sent-by-client",
			}},
		}},
	}})
	require.NoError(t, err)
	assert.Empty(t, created.GetKubernetes().GetKubeconfig().GetKubeconfigHash())
	assert.True(t, created.GetKubernetes().GetKubeconfig().GetContentSet())
	first := created.GetSecretStates()["kubeconfig"]
	require.NotNil(t, first)
	assert.Len(t, first.GetRevision(), 32)
	assert.NotNil(t, first.GetChangeTime())

	update := func(content string) *telescopev1.Connection {
		t.Helper()
		out, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
			Connection: &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
				Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{Content: content}},
			}}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"kubernetes.kubeconfig.content"}},
		})
		require.NoError(t, err)
		return out
	}
	assert.Equal(t, first.GetRevision(), update("apiVersion: v1").GetSecretStates()["kubeconfig"].GetRevision(),
		"the same value sent again keeps the revision")
	renamed, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: slug, Name: "Renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.Equal(t, first.GetRevision(), renamed.GetSecretStates()["kubeconfig"].GetRevision(),
		"a write without the secret keeps the revision")
	changed := update("apiVersion: v1\nkind: Config")
	assert.NotEqual(t, first.GetRevision(), changed.GetSecretStates()["kubeconfig"].GetRevision())
	assert.Empty(t, changed.GetKubernetes().GetKubeconfig().GetKubeconfigHash())
}

func TestGRPCConnections_ADryRunDoesNotTellARightGuessOfASecret(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, slug)
	sent := clickhouseConnection(slug, "Prod")
	sent.GetClickhouse().Password = "s3cret"
	created, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: sent})
	require.NoError(t, err)
	before := created.GetSecretStates()["password"].GetRevision()
	require.NotEmpty(t, before)

	guess := func(password string) *telescopev1.Connection {
		t.Helper()
		out, err := c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
			Connection:   &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{Password: password}}},
			UpdateMask:   &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.password"}},
			ValidateOnly: true,
		})
		require.NoError(t, err)
		return out
	}
	right, wrong := guess("s3cret"), guess("other")
	assert.NotEqual(t, before, right.GetSecretStates()["password"].GetRevision(), "a right guess looks like a change")
	assert.NotEqual(t, before, wrong.GetSecretStates()["password"].GetRevision())
	assert.Equal(t, created.GetEtag() == right.GetEtag(), created.GetEtag() == wrong.GetEtag(), "the etag does not tell them apart")
	stored, err := c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
	assert.Equal(t, before, stored.GetSecretStates()["password"].GetRevision())
	assert.Equal(t, created.GetEtag(), stored.GetEtag())
}

func TestGRPCConnections_SlugRules(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, slug)

	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "A")})
	require.NoError(t, err)
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "B")})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	name := "Generated " + slug
	generated, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection("", name)})
	require.NoError(t, err)
	dropConnection(t, c, ctx, generated.GetSlug())
	assert.Contains(t, generated.GetSlug(), "generated", "an empty slug is built from the name")

	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: slug},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"slug"}},
	})
	assert.Contains(t, violations(t, err), "update_mask", "the slug cannot change")

	_, err = c.conns.UpdateConnection(ctx, &telescopev1.UpdateConnectionRequest{
		Connection: &telescopev1.Connection{Slug: slug, Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "x"}}},
	})
	assert.Contains(t, violations(t, err), "connection.docker", "the kind cannot change")

	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Name: "x", Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{}},
	}})
	got := violations(t, err)
	assert.Contains(t, got, "connection.clickhouse.host")
	assert.Contains(t, got, "connection.clickhouse.ssl")
}

func TestGRPCConnections_AccessIsTheDomains(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	viewer, viewerCtx := grpcNobody(t, s)
	_, strangerCtx := grpcNobody(t, s)
	slug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, slug)
	created, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "Prod")})
	require.NoError(t, err)

	connID := connectionIDBySlug(t, s, created.GetSlug())
	testutil.GrantConnectionRoleToUserFixture(t, s, connID, viewer.ID, rbac.RoleConnectionViewer)

	_, err = c.conns.GetConnection(strangerCtx, &telescopev1.GetConnectionRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err), "an object the caller cannot see does not exist")
	_, err = c.conns.UpdateConnection(strangerCtx, &telescopev1.UpdateConnectionRequest{Connection: &telescopev1.Connection{Slug: slug, Name: "x"}})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.conns.DeleteConnection(strangerCtx, &telescopev1.DeleteConnectionRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.conns.TestConnection(strangerCtx, &telescopev1.TestConnectionRequest{Slug: slug})
	assert.Equal(t, codes.NotFound, status.Code(err))
	assert.Equal(t, "connection not found or you have no permission to read it", status.Convert(err).Message())

	_, err = c.conns.GetConnection(viewerCtx, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
	_, err = c.conns.UpdateConnection(viewerCtx, &telescopev1.UpdateConnectionRequest{Connection: &telescopev1.Connection{Slug: slug, Name: "x"}})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "visible but not editable")
	_, err = c.conns.DeleteConnection(viewerCtx, &telescopev1.DeleteConnectionRequest{Slug: slug})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = c.conns.TestConnection(viewerCtx, &telescopev1.TestConnectionRequest{Slug: slug})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
	_, err = c.conns.CreateConnection(viewerCtx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection("", "x")})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))

	list, err := c.conns.ListConnections(strangerCtx, &telescopev1.ListConnectionsRequest{Filter: bySlug(slug)})
	require.NoError(t, err)
	assert.Empty(t, list.GetConnections())
}

func connectionIDBySlug(t *testing.T, s store.Store, slug string) int64 {
	t.Helper()
	row, err := s.GetConnectionBySlug(context.Background(), slug)
	require.NoError(t, err)
	return row.ID
}

func TestGRPCConnections_TestNeedsAnExistingConnection(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	_, err := c.conns.TestConnection(ctx, &telescopev1.TestConnectionRequest{Slug: testutil.UniqueSlug(t, "missing")})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCConnections_ScopedTokenStaysInItsScope(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	u, _ := grpcManager(t, s)
	scoped := testutil.WithBearer(context.Background(), issueToken(t, s, u.ID, store.APITokenModeScoped, nil,
		store.APITokenScope{Kind: store.ScopeKindGlobal, Permissions: []string{rbac.PermGlobalCreateSource}}))

	_, err := c.conns.CreateConnection(scoped, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection("", "x")})
	assert.Equal(t, codes.PermissionDenied, status.Code(err), "the owner may create connections, the token may not")
}

func TestGRPCConnections_ServiceAccountToken(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	admin := testutil.CreateAdminUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	sa, err := s.CreateServiceAccount(context.Background(), store.CreateServiceAccountParams{
		Username: "grpc-" + testutil.UniqueProviderID(t), CreatedBy: admin.ID, OwnerRole: rbac.RoleServiceAccountOwner,
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = s.DeleteUser(context.Background(), sa.ID) })
	require.NoError(t, s.GrantGlobalRoleToUser(context.Background(), sa.ID, rbac.RoleGlobalConnectionManager))
	ctx := testutil.WithBearer(context.Background(), issueToken(t, s, sa.ID, store.APITokenModeFull, nil))

	slug := testutil.UniqueSlug(t, "sa-conn")
	dropConnection(t, c, ctx, slug)
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, "By a robot")})
	require.NoError(t, err)
	_, err = c.conns.GetConnection(ctx, &telescopev1.GetConnectionRequest{Slug: slug})
	require.NoError(t, err)
}

func TestGRPCConnections_DeleteRefusesWhileInUse(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)

	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	_, err = c.conns.DeleteConnection(ctx, &telescopev1.DeleteConnectionRequest{Slug: connSlug})
	assert.Equal(t, codes.FailedPrecondition, status.Code(err))
	info := errorInfo(err)
	require.NotNil(t, info)
	assert.Equal(t, telescopev1.ErrorReason_CONNECTION_IN_USE.String(), info.GetReason())
	assert.Equal(t, "1", info.GetMetadata()["source_count"])
}

func TestGRPCConnections_PagesToTheEnd(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	tag := testutil.UniqueSlug(t, "pg")
	for i := range 5 {
		slug := fmt.Sprintf("%s-%d", tag, i)
		dropConnection(t, c, ctx, slug)
		_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(slug, fmt.Sprintf("conn %d %s", i, tag))})
		require.NoError(t, err)
	}

	var seen []string
	req := &telescopev1.ListConnectionsRequest{PageSize: 2, Filter: slugPrefix(tag), OrderBy: "slug desc"}
	for range 10 {
		page, err := c.conns.ListConnections(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, int32(5), page.GetTotalSize())
		for _, conn := range page.GetConnections() {
			seen = append(seen, conn.GetSlug())
		}
		if page.GetNextPageToken() == "" {
			break
		}
		req.PageToken = page.GetNextPageToken()
	}
	assert.Equal(t, []string{tag + "-4", tag + "-3", tag + "-2", tag + "-1", tag + "-0"}, seen)

	first, err := c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{PageSize: 2, Filter: slugPrefix(tag)})
	require.NoError(t, err)
	_, err = c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{PageSize: 2, Filter: bySlug("other"), PageToken: first.GetNextPageToken()})
	assert.Contains(t, violations(t, err), "page_token", "a token belongs to its query")

	_, err = c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{OrderBy: "host"})
	assert.Contains(t, violations(t, err), "order_by")
}

func TestGRPCSources_Lifecycle(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)

	created, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)
	assert.Equal(t, srcSlug, created.GetSlug())
	assert.NotEmpty(t, created.GetUid())
	assert.Equal(t, connSlug, created.GetConnection())
	assert.Equal(t, telescopev1.ConnectionKind_CONNECTION_KIND_CLICKHOUSE, created.GetKind())
	assert.True(t, created.GetSupportRawQuery())
	assert.True(t, created.GetExecuteQueryOnOpen())
	assert.NotNil(t, created.GetCreateTime())
	assert.NotNil(t, created.GetUpdateTime())
	require.Len(t, created.GetColumns(), 2)

	got, err := c.sources.GetSource(ctx, &telescopev1.GetSourceRequest{Slug: srcSlug})
	require.NoError(t, err)
	assert.Equal(t, "events", got.GetClickhouse().GetTable())
	descriptions := map[string]string{}
	for _, col := range got.GetColumns() {
		descriptions[col.GetName()] = col.GetDescription()
	}
	assert.Equal(t, map[string]string{"ts": "", "body": "The log line"}, descriptions)

	_, err = c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: srcSlug, Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
			Columns: []*telescopev1.Column{{Name: "ts", Type: "DateTime"}, {Name: "body", Type: "String", Description: strings.Repeat("x", 1025)}},
		}}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.columns"}},
	})
	assert.Contains(t, violations(t, err)["source.clickhouse.columns"], "description is longer than 1024 characters")

	list, err := c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{Filter: bySlug(srcSlug), Access: telescopev1.SourceAccess_SOURCE_ACCESS_USE})
	require.NoError(t, err)
	require.Len(t, list.GetSources(), 1)
	assert.Len(t, list.GetSources()[0].GetColumns(), 2, "a list item is the full object")

	updated, err := c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{
			Slug: srcSlug, Name: "not in the mask",
			Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
				Table:   "events_v2",
				Columns: []*telescopev1.Column{{Name: "ts", Type: "DateTime"}, {Name: "body", Type: "String"}, {Name: "level", Type: "String"}},
			}},
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.columns", "clickhouse.table"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Events", updated.GetName())
	assert.Len(t, updated.GetColumns(), 3)
	assert.Len(t, updated.GetClickhouse().GetColumns(), 3)
	assert.Equal(t, "events_v2", updated.GetClickhouse().GetTable())
	assert.Equal(t, "logs", updated.GetClickhouse().GetDatabase())

	_, err = c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: srcSlug, Config: &telescopev1.Source_Clickhouse{Clickhouse: &telescopev1.ClickHouseSource{
			TimeColumn: "missing",
		}}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.time_column"}},
	})
	assert.Contains(t, violations(t, err), "source.clickhouse.time_column")

	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Again", connSlug)})
	assert.Equal(t, codes.AlreadyExists, status.Code(err))

	_, err = c.sources.DeleteSource(ctx, &telescopev1.DeleteSourceRequest{Slug: srcSlug})
	require.NoError(t, err)
	_, err = c.sources.GetSource(ctx, &telescopev1.GetSourceRequest{Slug: srcSlug})
	assert.Equal(t, codes.NotFound, status.Code(err))
}

func TestGRPCSources_KindMustMatchTheConnection(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "dock")
	dropConnection(t, c, ctx, connSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connSlug, Name: "Docker",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)

	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(testutil.UniqueSlug(t, "src"), "x", connSlug)})
	assert.Contains(t, violations(t, err), "source.connection")
}

func TestGRPCSources_AccessIsTheDomains(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	_, strangerCtx := grpcNobody(t, s)
	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	_, err = c.sources.GetSource(strangerCtx, &telescopev1.GetSourceRequest{Slug: srcSlug})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.sources.DeleteSource(strangerCtx, &telescopev1.DeleteSourceRequest{Slug: srcSlug})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.sources.UpdateSource(strangerCtx, &telescopev1.UpdateSourceRequest{Source: &telescopev1.Source{Slug: srcSlug, Name: "x"}})
	assert.Equal(t, codes.NotFound, status.Code(err))
	_, err = c.sources.CreateSource(strangerCtx, &telescopev1.CreateSourceRequest{Source: clickhouseSource("", "x", connSlug)})
	assert.Equal(t, codes.PermissionDenied, status.Code(err))
}

func TestGRPCSources_PagesAndSorts(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "conn")
	dropConnection(t, c, ctx, connSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	tag := testutil.UniqueSlug(t, "pg")
	for i := range 3 {
		slug := fmt.Sprintf("%s-%d", tag, i)
		dropSource(t, c, ctx, slug)
		_, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "src "+slug, connSlug)})
		require.NoError(t, err)
	}

	var seen []string
	req := &telescopev1.ListSourcesRequest{PageSize: 2, Filter: slugPrefix(tag), OrderBy: "create_time"}
	for range 10 {
		page, err := c.sources.ListSources(ctx, req)
		require.NoError(t, err)
		assert.Equal(t, int32(3), page.GetTotalSize())
		for _, src := range page.GetSources() {
			seen = append(seen, src.GetSlug())
		}
		if page.GetNextPageToken() == "" {
			break
		}
		req.PageToken = page.GetNextPageToken()
	}
	assert.Equal(t, []string{tag + "-0", tag + "-1", tag + "-2"}, seen)

	first, err := c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{PageSize: 1, Filter: slugPrefix(tag)})
	require.NoError(t, err)
	_, err = c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{
		PageSize: 1, Filter: slugPrefix(tag), Access: telescopev1.SourceAccess_SOURCE_ACCESS_USE, PageToken: first.GetNextPageToken(),
	})
	assert.Contains(t, violations(t, err), "page_token", "a token belongs to its access")
}

func TestGRPCSources_HiddenConnectionLooksMissing(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ownerCtx := grpcManager(t, s)
	_, otherCtx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "dock")
	dropConnection(t, c, ownerCtx, connSlug)
	_, err := c.conns.CreateConnection(ownerCtx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connSlug, Name: "Docker",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)

	_, err = c.sources.CreateSource(otherCtx, &telescopev1.CreateSourceRequest{Source: clickhouseSource("", "x", connSlug)})
	got := violations(t, err)
	assert.Equal(t, "connection not found or you have no permission to read it", got["source.connection"],
		"a connection the caller cannot read must not give away that it exists, or its kind")

	_, err = c.sources.CreateSource(otherCtx, &telescopev1.CreateSourceRequest{Source: clickhouseSource("", "x", testutil.UniqueSlug(t, "none"))})
	assert.Equal(t, got["source.connection"], violations(t, err)["source.connection"], "the same answer as for a missing one")
}

func TestGRPCSources_MissingAndClearedFieldsAreInvalid(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)

	_, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{})
	assert.Contains(t, violations(t, err), "source.name", "a request without a source names what is missing")
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{})
	assert.Contains(t, violations(t, err), "connection.name")

	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Prod")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Events", connSlug)})
	require.NoError(t, err)

	_, err = c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source:     &telescopev1.Source{Slug: srcSlug},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"connection"}},
	})
	assert.Contains(t, violations(t, err), "source.connection", "clearing a required field is refused, not ignored")

	src := clickhouseSource(testutil.UniqueSlug(t, "src"), "x", connSlug)
	src.GetClickhouse().DefaultChosenColumns = nil
	_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: src})
	assert.Contains(t, violations(t, err), "source.clickhouse.default_chosen_columns")
}

func TestGRPCSources_DockerColumnsAreFixed(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "dock")
	srcSlug := testutil.UniqueSlug(t, "containers")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connSlug, Name: "Docker",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)

	created, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: srcSlug, Name: "Containers", Connection: connSlug,
		Columns: []*telescopev1.Column{{Name: "ignored", Type: "String"}},
		Config:  &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{}},
	}})
	require.NoError(t, err, "a docker source needs no columns: they are the kind's own")
	names := []string{}
	for _, col := range created.GetColumns() {
		names = append(names, col.GetName())
	}
	assert.Contains(t, names, "container_name")
	assert.Contains(t, names, "time")
	assert.NotContains(t, names, "ignored", "output-only columns sent on create are ignored")
	assert.Equal(t, []string{"stream", "container_name", "body"}, created.GetDocker().GetDefaultChosenColumns())

	updated, err := c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: srcSlug, Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
			DefaultChosenColumns: []string{"body"},
		}}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"docker.default_chosen_columns"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"body"}, updated.GetDocker().GetDefaultChosenColumns())
	assert.Len(t, updated.GetColumns(), len(created.GetColumns()), "the fixed columns stay")
}

func TestGRPCSources_DockerColumnDescriptions(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "dock")
	srcSlug := testutil.UniqueSlug(t, "containers")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: connSlug, Name: "Docker",
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)

	created, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
		Slug: srcSlug, Name: "Containers", Connection: connSlug,
		Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
			ColumnDescriptions: map[string]string{"body": "  What the payments service printed  "},
		}},
	}})
	require.NoError(t, err)
	got := created.GetDocker().GetColumnDescriptions()
	assert.Equal(t, "What the payments service printed", got["body"])
	assert.Equal(t, "stdout or stderr", got["stream"], "a column left out has the default")
	assert.Len(t, got, len(created.GetColumns()), "every column is named")
	for _, col := range created.GetColumns() {
		assert.Equal(t, got[col.GetName()], col.GetDescription(), "Source.columns carries the same text")
	}

	updated, err := c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source: &telescopev1.Source{Slug: srcSlug, Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
			ColumnDescriptions: map[string]string{"stream": "Which pipe", "labels": ""},
		}}},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"docker.column_descriptions"}},
	})
	require.NoError(t, err)
	got = updated.GetDocker().GetColumnDescriptions()
	assert.Equal(t, "Which pipe", got["stream"])
	assert.Equal(t, "The log line", got["body"], "the map replaces the old one: body is back to its default")
	assert.Equal(t, "Container labels", got["labels"], "empty means the default")

	kept, err := c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
		Source:     &telescopev1.Source{Slug: srcSlug, Name: "Renamed"},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "Which pipe", kept.GetDocker().GetColumnDescriptions()["stream"], "outside the mask they stay")

	for _, tc := range []struct {
		descriptions map[string]string
		want         string
	}{
		{map[string]string{"pod": "x"}, `a docker source has no column "pod"`},
		{map[string]string{"body": strings.Repeat("x", 1025)}, `column "body": description is longer than 1024 characters`},
	} {
		_, err = c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
			Source: &telescopev1.Source{Slug: srcSlug, Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{
				ColumnDescriptions: tc.descriptions,
			}}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"docker.column_descriptions"}},
		})
		assert.Equal(t, tc.want, violations(t, err)["source.docker.column_descriptions"])
	}
}

func TestGRPCSources_UpdateKeepsFieldsTheKindDoesNotExpose(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	pool := s.(*pgstore.Store).Pool()

	connections := map[string]*telescopev1.Connection{
		"docker": {Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}}},
		"kubernetes": {Config: &telescopev1.Connection_Kubernetes{Kubernetes: &telescopev1.KubernetesConnection{
			Auth: &telescopev1.KubernetesConnection_Kubeconfig{Kubeconfig: &telescopev1.KubernetesKubeconfig{
				Content: "apiVersion: v1",
			}},
		}}},
	}
	branches := map[string]*telescopev1.Source{
		"docker":     {Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{}}},
		"kubernetes": {Config: &telescopev1.Source_Kubernetes{Kubernetes: &telescopev1.KubernetesSource{}}},
	}
	for kind, conn := range connections {
		t.Run(kind, func(t *testing.T) {
			connSlug := testutil.UniqueSlug(t, "conn")
			srcSlug := testutil.UniqueSlug(t, "src")
			dropConnection(t, c, ctx, connSlug)
			dropSource(t, c, ctx, srcSlug)
			conn.Slug, conn.Name = connSlug, "conn"
			_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: conn})
			require.NoError(t, err)
			src := branches[kind]
			src.Slug, src.Name, src.Connection = srcSlug, "src", connSlug
			_, err = c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: src})
			require.NoError(t, err)

			_, err = pool.Exec(context.Background(),
				`UPDATE sources SET time_column = 'body', date_column = 'labels', severity_column = 'status' WHERE slug = $1`, srcSlug)
			require.NoError(t, err)

			_, err = c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
				Source:     &telescopev1.Source{Slug: srcSlug, Name: "renamed"},
				UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"name"}},
			})
			require.NoError(t, err)

			var timeCol, dateCol, severityCol, name string
			require.NoError(t, pool.QueryRow(context.Background(),
				`SELECT time_column, date_column, severity_column, name FROM sources WHERE slug = $1`, srcSlug).
				Scan(&timeCol, &dateCol, &severityCol, &name))
			assert.Equal(t, "renamed", name)
			assert.Equal(t, []string{"body", "labels", "status"}, []string{timeCol, dateCol, severityCol},
				"fields outside the mask stay, including ones this kind does not show in the API")
		})
	}
}

func bySlug(slug string) string {
	return `slug = "` + slug + `"`
}

func slugPrefix(prefix string) string {
	return `slug like "` + prefix + `%"`
}

func TestGRPCSourcesAndConnections_FilterByEveryField(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "fconn")
	srcSlug := testutil.UniqueSlug(t, "fsrc")
	dropConnection(t, c, ctx, connSlug)
	dropSource(t, c, ctx, srcSlug)
	conn, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Filtered")})
	require.NoError(t, err)
	src, err := c.sources.CreateSource(ctx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Filtered", connSlug)})
	require.NoError(t, err)

	listConns := func(filter string) ([]*telescopev1.Connection, error) {
		res, err := c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{Filter: filter, PageSize: 200})
		return res.GetConnections(), err
	}
	filteringtest.FindsByEveryField(t, connections.Filter, conn, listConns, func(a, b *telescopev1.Connection) bool { return a.GetSlug() == b.GetSlug() })

	listSources := func(filter string) ([]*telescopev1.Source, error) {
		res, err := c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{Filter: filter, PageSize: 200})
		return res.GetSources(), err
	}
	filteringtest.FindsByEveryField(t, sources.Filter, src, listSources, func(a, b *telescopev1.Source) bool { return a.GetSlug() == b.GetSlug() })

	got, err := listSources(`kind = "CONNECTION_KIND_CLICKHOUSE" and connection = "` + connSlug + `" and name ~ "^Filt"`)
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, srcSlug, got[0].GetSlug())

	_, err = c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{Filter: `kind = "clickhouse"`})
	assert.Contains(t, violations(t, err)["filter"], "allowed: CONNECTION_KIND_CLICKHOUSE")
	_, err = c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{Filter: `table = "events"`})
	assert.Contains(t, violations(t, err)["filter"], `unknown field "table"`)
	_, err = c.sources.ListSources(ctx, &telescopev1.ListSourcesRequest{OrderBy: "columns"})
	assert.Contains(t, violations(t, err)["order_by"], `unknown field "columns"`)
	_, err = c.conns.ListConnections(ctx, &telescopev1.ListConnectionsRequest{OrderBy: "kind desc", Filter: `name = `})
	assert.Contains(t, violations(t, err)["filter"], "parse error")
}

func TestGRPCSources_FilterDoesNotTellAHiddenConnection(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ownerCtx := grpcManager(t, s)
	connSlug := testutil.UniqueSlug(t, "hconn")
	srcSlug := testutil.UniqueSlug(t, "hsrc")
	dropConnection(t, c, ownerCtx, connSlug)
	dropSource(t, c, ownerCtx, srcSlug)
	_, err := c.conns.CreateConnection(ownerCtx, &telescopev1.CreateConnectionRequest{Connection: clickhouseConnection(connSlug, "Hidden")})
	require.NoError(t, err)
	_, err = c.sources.CreateSource(ownerCtx, &telescopev1.CreateSourceRequest{Source: clickhouseSource(srcSlug, "Visible", connSlug)})
	require.NoError(t, err)

	reader := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	row, err := s.GetSourceBySlug(context.Background(), srcSlug)
	require.NoError(t, err)
	require.NoError(t, s.GrantSourceRoleToUser(context.Background(), row.ID, reader.ID, rbac.RoleSourceViewer))
	readerCtx := testutil.WithBearer(context.Background(), issueToken(t, s, reader.ID, store.APITokenModeFull, nil))

	list := func(filter string) []string {
		res, err := c.sources.ListSources(readerCtx, &telescopev1.ListSourcesRequest{Filter: filter})
		require.NoError(t, err, filter)
		var slugs []string
		for _, src := range res.GetSources() {
			slugs = append(slugs, src.GetSlug())
		}
		return slugs
	}
	shown := list(bySlug(srcSlug))
	require.Equal(t, []string{srcSlug}, shown)
	assert.Empty(t, list(bySlug(srcSlug)+` and connection = "`+connSlug+`"`), "the filter must not tell which connection it is")
	assert.Empty(t, list(bySlug(srcSlug)+` and connection ~ "^h"`))
	assert.Equal(t, []string{srcSlug}, list(bySlug(srcSlug)+` and connection = ""`), "it is found the way it is shown: without one")
}
