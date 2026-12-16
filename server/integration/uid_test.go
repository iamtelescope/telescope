package integration

import (
	"context"
	"encoding/json"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/store"
	pgstore "github.com/iamtelescope/telescope/internal/store/postgres"
	"github.com/iamtelescope/telescope/internal/testutil"
)

var uuidFormat = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type uidCase struct {
	table  string
	create func(t *testing.T) int64
	update func(t *testing.T, id int64)
	remove func(t *testing.T, id int64)
}

func uidOf(t *testing.T, s store.Store, table string, id int64) string {
	t.Helper()
	var uid string
	err := s.(*pgstore.Store).Pool().QueryRow(context.Background(),
		`SELECT uid::text FROM `+table+` WHERE id = $1`, id).Scan(&uid)
	require.NoError(t, err)
	return uid
}

func exec(t *testing.T, s store.Store, sql string, args ...any) {
	t.Helper()
	_, err := s.(*pgstore.Store).Pool().Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func TestUID_IdentifiesTheObjectNotTheSlug(t *testing.T) {
	s := requireStore(t)
	ctx := context.Background()
	owner := testutil.CreateLocalUser(t, s, testutil.UniqueUsername(t), "p@ssword12")

	username := testutil.UniqueUsername(t)
	groupSlug := testutil.UniqueSlug(t, "grp")
	connSlug := testutil.UniqueSlug(t, "conn")
	srcSlug := testutil.UniqueSlug(t, "src")
	tokenSlug := testutil.UniqueSlug(t, "tok")
	conn := testutil.CreateConnection(t, s, "clickhouse", testutil.UniqueSlug(t, "host"), validClickhouseData)
	viewSource := testutil.CreateSource(t, s, "clickhouse", testutil.UniqueSlug(t, "views"), &conn)

	cases := []uidCase{
		{
			table: "users",
			create: func(t *testing.T) int64 {
				return testutil.CreateLocalUser(t, s, username, "p@ssword12").ID
			},
			update: func(t *testing.T, id int64) { require.NoError(t, s.UpdateUserLastLogin(ctx, id, time.Now())) },
			remove: func(t *testing.T, id int64) { require.NoError(t, s.DeleteUser(ctx, id)) },
		},
		{
			table: "groups",
			create: func(t *testing.T) int64 {
				_, err := s.EnsureGroup(ctx, groupSlug)
				require.NoError(t, err)
				g, err := s.GetGroupBySlug(ctx, groupSlug)
				require.NoError(t, err)
				t.Cleanup(func() { exec(t, s, `DELETE FROM groups WHERE id = $1`, g.ID) })
				return g.ID
			},
			update: func(t *testing.T, id int64) { require.NoError(t, s.UpdateGroupName(ctx, id, "Renamed")) },
			remove: func(t *testing.T, id int64) { require.NoError(t, s.DeleteGroup(ctx, id)) },
		},
		{
			table: "connections",
			create: func(t *testing.T) int64 {
				return testutil.CreateConnection(t, s, "docker", connSlug, validDockerConnectionData)
			},
			update: func(t *testing.T, id int64) {
				require.NoError(t, s.UpdateConnection(ctx, store.UpdateConnectionParams{
					ID: id, Kind: "docker", Name: "Renamed", Data: json.RawMessage(validDockerConnectionData),
				}))
			},
			remove: func(t *testing.T, id int64) { require.NoError(t, s.DeleteConnection(ctx, id)) },
		},
		{
			table: "sources",
			create: func(t *testing.T) int64 {
				return testutil.CreateSource(t, s, "clickhouse", srcSlug, &conn)
			},
			update: func(t *testing.T, id int64) {
				row, err := s.GetSourceBySlug(ctx, srcSlug)
				require.NoError(t, err)
				require.NoError(t, s.UpdateSource(ctx, store.UpdateSourceParams{
					ID: id, Slug: row.Slug, Name: "Renamed", TimeColumn: row.TimeColumn,
					Columns: row.Columns, DefaultChosenColumns: row.DefaultChosenColumns,
					ContextColumns: row.ContextColumns, ConnectionID: row.ConnectionID, Data: row.Data,
				}))
			},
			remove: func(t *testing.T, id int64) { require.NoError(t, s.DeleteSourceBySlug(ctx, srcSlug)) },
		},
		{
			table: "api_tokens",
			create: func(t *testing.T) int64 {
				var id int64
				err := s.(*pgstore.Store).Pool().QueryRow(ctx,
					`INSERT INTO api_tokens (user_id, token, name, prefix, slug) VALUES ($1, $2, 'CI', 'tlsc_', $3) RETURNING id`,
					owner.ID, testutil.UniqueSlug(t, "hash"), tokenSlug).Scan(&id)
				require.NoError(t, err)
				t.Cleanup(func() { exec(t, s, `DELETE FROM api_tokens WHERE id = $1`, id) })
				return id
			},
			update: func(t *testing.T, id int64) { require.NoError(t, s.TouchAPIToken(ctx, id, time.Now())) },
			remove: func(t *testing.T, id int64) { exec(t, s, `DELETE FROM api_tokens WHERE id = $1`, id) },
		},
		{
			table: "saved_views",
			create: func(t *testing.T) int64 {
				v, err := s.CreateSavedView(ctx, savedViewParams(viewSource, owner.ID, "errors", "personal"))
				require.NoError(t, err)
				return v.ID
			},
			update: func(t *testing.T, id int64) {
				require.NoError(t, s.UpdateSavedView(ctx, store.UpdateSavedViewParams{
					ID: id, Name: "Renamed", Scope: "personal", Data: json.RawMessage(`{}`), UpdatedByID: &owner.ID,
				}))
			},
			remove: func(t *testing.T, id int64) { require.NoError(t, s.DeleteSavedView(ctx, id)) },
		},
	}

	for _, tc := range cases {
		t.Run(tc.table, func(t *testing.T) {
			first := tc.create(t)
			uid := uidOf(t, s, tc.table, first)
			assert.Regexp(t, uuidFormat, uid, "the database gives every row a uid")

			tc.update(t, first)
			assert.Equal(t, uid, uidOf(t, s, tc.table, first), "an update never changes the uid")

			tc.remove(t, first)
			again := tc.create(t)
			assert.NotEqual(t, uid, uidOf(t, s, tc.table, again),
				"recreated under the same address, it is a different object and says so")
		})
	}
}

func TestMigrations_EveryEntityHasAUID(t *testing.T) {
	s := requireStore(t)
	pool := s.(*pgstore.Store).Pool()
	for _, table := range []string{"users", "groups", "connections", "sources", "api_tokens", "saved_views"} {
		var nullable, def string
		err := pool.QueryRow(context.Background(), `
			SELECT is_nullable, coalesce(column_default, '') FROM information_schema.columns
			WHERE table_schema = current_schema() AND table_name = $1 AND column_name = 'uid' AND data_type = 'uuid'`,
			table).Scan(&nullable, &def)
		require.NoError(t, err, "%s has a uuid uid column", table)
		assert.Equal(t, "NO", nullable, "%s.uid is NOT NULL", table)
		assert.Contains(t, def, "gen_random_uuid()", "%s.uid is filled by the database", table)

		var unique bool
		err = pool.QueryRow(context.Background(), `
			SELECT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = $1 AND contype = 'u')`,
			table+"_uid_key").Scan(&unique)
		require.NoError(t, err)
		assert.True(t, unique, "%s_uid_key keeps uids unique", table)
	}
}
