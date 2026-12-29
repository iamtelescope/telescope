package integration

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	telescopev1 "github.com/iamtelescope/telescope/api/gen/go/telescope/v1"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
	"github.com/iamtelescope/telescope/internal/testutil"
)

func refusingClickhouse(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, "Code: 47. DB::Exception: Unknown expression identifier `tenant`. (UNKNOWN_IDENTIFIER)")
	}))
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	require.NoError(t, err)
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err)
	return fmt.Sprintf(`{"host":%q,"port":%d,"user":"default","ssl":false,"verify":false}`, u.Hostname(), port), &asked
}

func TestGRPCSources_RowFilterIsCheckedWhenItIsSaved(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	connData, asked := refusingClickhouse(t)
	conn, slug := testutil.UniqueSlug(t, "rfc"), testutil.UniqueSlug(t, "rfs")
	testutil.CreateConnection(t, s, "clickhouse", conn, connData)
	dropSource(t, c.grpcClients, admin, slug)

	src := clickhouseSource(slug, "Tenant", conn)
	src.GetClickhouse().RowFilter = "tenant = 10"
	_, err := c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: src})
	assert.Contains(t, violations(t, err)["source.clickhouse.row_filter"], "Unknown expression identifier")
	_, err = c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: slug})
	require.Error(t, err, "a refused source is not stored")

	src.GetClickhouse().RowFilter = "  "
	asked.Store(0)
	_, err = c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: src})
	require.NoError(t, err)
	assert.Zero(t, asked.Load(), "an empty row filter asks the database nothing")

	update := func(in *telescopev1.Source, paths ...string) error {
		in.Slug = slug
		_, err := c.sources.UpdateSource(admin, &telescopev1.UpdateSourceRequest{Source: in, UpdateMask: &fieldmaskpb.FieldMask{Paths: paths}})
		return err
	}
	branch := func(ch *telescopev1.ClickHouseSource) *telescopev1.Source {
		return &telescopev1.Source{Config: &telescopev1.Source_Clickhouse{Clickhouse: ch}}
	}
	get := func() *telescopev1.ClickHouseSource {
		got, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: slug})
		require.NoError(t, err)
		return got.GetClickhouse()
	}
	err = update(branch(&telescopev1.ClickHouseSource{RowFilter: "tenant = 10"}), "clickhouse.row_filter")
	assert.Contains(t, violations(t, err), "source.clickhouse.row_filter")
	assert.Empty(t, get().GetRowFilter())

	testutil.SetSourceData(t, s, slug, `{"database":"logs","table":"events","row_filter":"tenant = 10"}`)
	assert.Equal(t, "tenant = 10", get().GetRowFilter())
	asked.Store(0)
	require.NoError(t, update(&telescopev1.Source{Name: "Renamed"}, "name"))
	require.NoError(t, update(branch(&telescopev1.ClickHouseSource{Settings: "max_threads = 1"}), "clickhouse.settings"))
	assert.Zero(t, asked.Load(), "a change of another field does not check it again")
	err = update(branch(&telescopev1.ClickHouseSource{Table: "events2"}), "clickhouse.table")
	assert.Contains(t, violations(t, err), "source.clickhouse.row_filter", "the condition has to work on the new table")
	assert.Equal(t, "events", get().GetTable())

	asked.Store(0)
	require.NoError(t, update(branch(&telescopev1.ClickHouseSource{}), "clickhouse.row_filter"))
	assert.Empty(t, get().GetRowFilter())
	assert.Zero(t, asked.Load(), "it can be removed while the database is away")
}

func TestGRPCSources_RowFilterNeedsUse(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	connData, asked := refusingClickhouse(t)
	conn, slug := testutil.UniqueSlug(t, "rfuc"), testutil.UniqueSlug(t, "rfu")
	testutil.CreateConnection(t, s, "clickhouse", conn, connData)
	dropSource(t, c.grpcClients, admin, slug)
	_, err := c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: clickhouseSource(slug, "Tenant", conn)})
	require.NoError(t, err)
	row, err := s.GetSourceBySlug(t.Context(), slug)
	require.NoError(t, err)

	caller := func(perms ...string) context.Context {
		u := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")
		require.NoError(t, s.GrantSourceRoleToUser(t.Context(), row.ID, u.ID, customRole(t, s, rbac.RoleKindSource, perms...).Slug))
		return testutil.WithBearer(t.Context(), issueToken(t, s, u.ID, store.APITokenModeFull, nil))
	}
	editor, reader := caller(rbac.PermSourceRead, rbac.PermSourceEdit), caller(rbac.PermSourceRead, rbac.PermSourceEdit, rbac.PermSourceUse)
	set := func(ctx context.Context, filter string) error {
		_, err := c.sources.UpdateSource(ctx, &telescopev1.UpdateSourceRequest{
			Source: &telescopev1.Source{Slug: slug, Config: &telescopev1.Source_Clickhouse{
				Clickhouse: &telescopev1.ClickHouseSource{RowFilter: filter, Settings: "max_threads = 2"},
			}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"clickhouse.row_filter", "clickhouse.settings"}},
		})
		return err
	}
	asked.Store(0)
	assert.Contains(t, violations(t, set(editor, "tenant = 10"))["source.clickhouse.row_filter"], "permission use")
	assert.Zero(t, asked.Load(), "nothing runs in the database for a caller without use")
	assert.Contains(t, violations(t, set(reader, "tenant = 10"))["source.clickhouse.row_filter"], "Unknown expression identifier")

	testutil.SetSourceData(t, s, slug, `{"database":"logs","table":"events","row_filter":"tenant = 10"}`)
	require.NoError(t, set(editor, "tenant = 10"), "the same condition is not a change")
	assert.Contains(t, violations(t, set(editor, "tenant = 11"))["source.clickhouse.row_filter"], "permission use")
	require.NoError(t, set(editor, ""), "edit is enough to remove it")
}

func TestGRPCSources_RowFilterOfAFixedSchemaIsFlyQL(t *testing.T) {
	s := requireStore(t)
	c := newRBACClients(t, s)
	_, admin := grpcAdmin(t, s)
	conn, slug := testutil.UniqueSlug(t, "rfdc"), testutil.UniqueSlug(t, "rfd")
	testutil.CreateConnection(t, s, "docker", conn, `{"address":"tcp://127.0.0.1:1"}`)
	dropSource(t, c.grpcClients, admin, slug)
	create := func(filter string) error {
		_, err := c.sources.CreateSource(admin, &telescopev1.CreateSourceRequest{Source: &telescopev1.Source{
			Slug: slug, Name: "Containers", Connection: conn,
			Config: &telescopev1.Source_Docker{Docker: &telescopev1.DockerSource{RowFilter: filter}},
		}})
		return err
	}
	assert.Contains(t, violations(t, create("container_name = 'api")), "source.docker.row_filter")
	assert.Contains(t, violations(t, create("tenant = 'a'"))["source.docker.row_filter"], "tenant")
	require.NoError(t, create(" container_name = 'api' "), "the daemon is not asked")
	got, err := c.sources.GetSource(admin, &telescopev1.GetSourceRequest{Slug: slug})
	require.NoError(t, err)
	assert.Equal(t, "container_name = 'api'", got.GetDocker().GetRowFilter())
}
