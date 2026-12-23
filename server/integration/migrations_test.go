package integration

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/iamtelescope/telescope/internal/testutil"
)

func TestMigrations_DownThenUp(t *testing.T) {
	testutil.SkipIfNoStore(t)
	_ = requireStore(t)

	dsn := testDSN(t)

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)

	db.SetMaxOpenConns(1)

	require.NoError(t, db.Ping())

	schema := "migtest_" + strings.ReplaceAll(testutil.UniqueProviderID(t), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})

	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)

	require.NoError(t, goose.SetDialect("postgres"))

	require.NoError(t, goose.UpContext(context.Background(), db, testutil.MigrationsDir()))
	assertSchemaPresent(t, db, schema, true)

	require.NoError(t, goose.DownToContext(context.Background(), db, testutil.MigrationsDir(), 0))
	assertSchemaPresent(t, db, schema, false)

	require.NoError(t, goose.UpContext(context.Background(), db, testutil.MigrationsDir()))
	assertSchemaPresent(t, db, schema, true)
}

func assertSchemaPresent(t *testing.T, db *sql.DB, schema string, want bool) {
	t.Helper()
	tables := []string{"connections", "sources", "users", "sessions"}
	for _, table := range tables {
		var n int
		err := db.QueryRow(`
			SELECT count(*) FROM information_schema.tables
			WHERE table_schema = $1 AND table_name = $2
		`, schema, table).Scan(&n)
		require.NoError(t, err, "querying for %s", table)
		if want {
			assert.Equal(t, 1, n, "table %s should exist", table)
		} else {
			assert.Equal(t, 0, n, "table %s should not exist", table)
		}
	}
}

func testDSN(t *testing.T) string {
	t.Helper()
	return testutil.TestDSN()
}

func TestMigrations_SlugConstraints(t *testing.T) {
	testutil.SkipIfNoStore(t)
	_ = requireStore(t)

	db, err := sql.Open("pgx", testDSN(t))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	require.NoError(t, db.Ping())

	schema := "migslug_" + strings.ReplaceAll(testutil.UniqueProviderID(t), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})
	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)

	require.NoError(t, goose.SetDialect("postgres"))
	ctx := context.Background()
	require.NoError(t, goose.UpContext(ctx, db, testutil.MigrationsDir()))

	_, err = db.ExecContext(ctx, `
		INSERT INTO users(username, provider, password_hash) VALUES ('alice', 'local', 'h'), ('bob', 'local', 'h');
		INSERT INTO groups(name, slug) VALUES ('Admins', 'admins');
		INSERT INTO api_tokens(user_id, token, name, prefix, slug)
			SELECT id, 'h-' || username, 'CI', 'tlsc_', 'ci' FROM users;
	`)
	require.NoError(t, err, "two owners may both hold a token called ci")

	_, err = db.ExecContext(ctx, `INSERT INTO groups(name, slug) VALUES ('Admins', 'admins-2')`)
	require.NoError(t, err, "two groups may share a name")

	_, err = db.ExecContext(ctx, `
		INSERT INTO sources(kind, slug, name, description, time_column, date_column, uniq_column, severity_column,
			columns, default_chosen_columns, support_raw_query, context_columns)
			VALUES ('docker', 'logs', 'x', '', 't', '', '', '', '{}', '[]', FALSE, '{}'),
			       ('docker', 'other', 'x', '', 't', '', '', '', '{}', '[]', FALSE, '{}');
		INSERT INTO saved_views(slug, name, description, source_id, user_id, data)
			SELECT 'errors', 'x', '', s.id, u.id, '{}' FROM sources s, users u WHERE s.slug = 'logs' AND u.username = 'alice';
		INSERT INTO saved_views(slug, name, description, source_id, user_id, data)
			SELECT 'errors', 'x', '', s.id, u.id, '{}' FROM sources s, users u WHERE s.slug = 'other' AND u.username = 'bob';
		INSERT INTO saved_views(slug, name, description, source_id, user_id, data)
			SELECT 'orphaned', 'x', '', id, NULL, '{}' FROM sources WHERE slug = 'logs';
	`)
	require.NoError(t, err, "a saved view slug is unique per source, so another source may repeat it")

	for _, tc := range []struct {
		sql, constraint string
	}{
		{`INSERT INTO groups(name, slug) VALUES ('Bad', 'Bad_Slug')`, "groups_slug_format"},
		{`INSERT INTO groups(name, slug) VALUES ('Dup', 'admins')`, "groups_slug_key"},
		{`INSERT INTO connections(kind, slug, name, data) VALUES ('clickhouse', 'Prod_CH', 'x', '{}')`, "connections_slug_format"},
		{`INSERT INTO sources(kind, slug, name, description, time_column, date_column, uniq_column, severity_column,
			columns, default_chosen_columns, support_raw_query, context_columns)
			VALUES ('docker', '1abc', 'x', '', 't', '', '', '', '{}', '[]', FALSE, '{}')`, "sources_slug_format"},
		{`INSERT INTO users(username, kind, description) VALUES ('Bot.One', 'service_account', '')`, "users_service_account_slug_format"},
		{`INSERT INTO api_tokens(user_id, token, name, prefix, slug) SELECT id, 'h-x', 'x', 'tlsc_', 'ci-' FROM users WHERE username = 'alice'`, "api_tokens_slug_format"},
		{`INSERT INTO api_tokens(user_id, token, name, prefix, slug) SELECT id, 'h-y', 'x', 'tlsc_', 'ci' FROM users WHERE username = 'alice'`, "api_tokens_user_slug_key"},
		{`INSERT INTO saved_views(slug, name, description, source_id, user_id, data)
			SELECT 'errors', 'x', '', s.id, u.id, '{}' FROM sources s, users u WHERE s.slug = 'logs' AND u.username = 'bob'`, "saved_views_source_slug_key"},
		{`INSERT INTO saved_views(slug, name, description, source_id, user_id, data)
			SELECT 'orphaned', 'x', '', id, NULL, '{}' FROM sources WHERE slug = 'logs'`, "saved_views_source_slug_key"},
	} {
		_, err := db.ExecContext(ctx, tc.sql)
		assert.ErrorContains(t, err, tc.constraint, tc.sql)
	}

	_, err = db.ExecContext(ctx, `INSERT INTO users(username, provider, password_hash) VALUES ('Not_A_Slug', 'local', 'h')`)
	assert.NoError(t, err, "a person's username is not held to the slug format")
}

func TestMigrations_TheKubeconfigHashIsDropped(t *testing.T) {
	testutil.SkipIfNoStore(t)
	_ = requireStore(t)

	db, err := sql.Open("pgx", testDSN(t))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	schema := "mighash_" + strings.ReplaceAll(testutil.UniqueProviderID(t), "-", "")
	_, err = db.Exec("CREATE SCHEMA " + schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = db.Exec("DROP SCHEMA " + schema + " CASCADE")
		db.Close()
	})
	_, err = db.Exec("SET search_path TO " + schema)
	require.NoError(t, err)

	require.NoError(t, goose.SetDialect("postgres"))
	ctx := context.Background()
	require.NoError(t, goose.UpToContext(ctx, db, testutil.MigrationsDir(), 8))
	_, err = db.ExecContext(ctx, `
		INSERT INTO connections(kind, slug, name, data) VALUES
			('kubernetes', 'kube', 'x', '{"auth_mode":"kubeconfig","kubeconfig_hash":"abc"}'),
			('clickhouse', 'ch', 'x', '{"host":"h"}')`)
	require.NoError(t, err)
	require.NoError(t, goose.UpContext(ctx, db, testutil.MigrationsDir()))

	for slug, want := range map[string]string{"kube": `{"auth_mode":"kubeconfig"}`, "ch": `{"host":"h"}`} {
		var data string
		require.NoError(t, db.QueryRowContext(ctx, `SELECT data::text FROM connections WHERE slug = $1`, slug).Scan(&data))
		assert.JSONEq(t, want, data)
	}
}
