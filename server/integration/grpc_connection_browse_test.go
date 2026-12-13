package integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestConnectionBrowse_GRPC(t *testing.T) {
	s := requireStore(t)
	c := newGRPCClients(t, s)
	_, ctx := grpcManager(t, s)

	closed := testutil.UniqueSlug(t, "ch")
	dropConnection(t, c, ctx, closed)
	_, err := c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: closed, Name: closed,
		Config: &telescopev1.Connection_Clickhouse{Clickhouse: &telescopev1.ClickHouseConnection{
			Host: "127.0.0.1", Port: 1, User: "reader", Ssl: boolp(false), Verify: boolp(true),
		}},
	}})
	require.NoError(t, err)

	_, err = c.conns.ListConnectionDatabases(ctx, &telescopev1.ListConnectionDatabasesRequest{Connection: closed})
	assert.Equal(t, codes.Unavailable, status.Code(err), "%v", err)
	assert.Equal(t, telescopev1.ErrorReason_DATA_SOURCE_ERROR.String(), errorInfo(err).GetReason())

	_, err = c.conns.ListConnectionDatabases(ctx, &telescopev1.ListConnectionDatabasesRequest{Connection: closed, Catalog: "hive"})
	assert.Equal(t, "ClickHouse has no catalogs", violations(t, err)["catalog"])

	_, err = c.conns.GetConnectionTable(ctx, &telescopev1.GetConnectionTableRequest{Connection: closed, Database: "logs"})
	assert.Contains(t, violations(t, err), "table")

	docker := testutil.UniqueSlug(t, "docker")
	dropConnection(t, c, ctx, docker)
	_, err = c.conns.CreateConnection(ctx, &telescopev1.CreateConnectionRequest{Connection: &telescopev1.Connection{
		Slug: docker, Name: docker,
		Config: &telescopev1.Connection_Docker{Docker: &telescopev1.DockerConnection{Address: "unix:///var/run/docker.sock"}},
	}})
	require.NoError(t, err)
	_, err = c.conns.ListConnectionTables(ctx, &telescopev1.ListConnectionTablesRequest{Connection: docker, Database: "x"})
	assert.Equal(t, "a docker connection has no databases and tables", violations(t, err)["connection"])

	person := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
	personCtx := testutil.WithBearer(context.Background(), issueToken(t, s, person.ID, store.APITokenModeFull, nil))
	_, err = c.conns.ListConnectionDatabases(personCtx, &telescopev1.ListConnectionDatabasesRequest{Connection: closed})
	assert.Equal(t, codes.NotFound, status.Code(err), "without use the connection is not there")
}
