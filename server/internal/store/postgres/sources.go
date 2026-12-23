package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"

	"github.com/iamtelescope/telescope/internal/store"
)

const sourceColumns = `id, uid, kind, type, slug, name, description, time_column, date_column,
	uniq_column, severity_column, severity_rules, columns, transformers, renderers,
	default_chosen_columns, support_raw_query, execute_query_on_open, context_columns,
	conn_id, data, query_mode, created_at, updated_at, managed_by`

func (s *Store) ListSources(ctx context.Context) ([]store.Source, error) {
	var rows []store.Source
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT `+sourceSelect+` FROM sources ORDER BY id`); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

var sourceColumnsQualified = qualifyColumns(sourceColumns, "s")

var sourceSelect = sourceColumns + ", " + etagColumn("sources")

func sourceSortColumn(key store.SourceSort) string {
	switch key {
	case store.SourceSortSlug:
		return "s.slug"
	case store.SourceSortKind:
		return "s.kind"
	case store.SourceSortType:
		return "s.type"
	case store.SourceSortConnection:
		return "s.connection_sort"
	case store.SourceSortDescription:
		return "lower(s.description)"
	case store.SourceSortCreatedAt:
		return "s.created_at"
	case store.SourceSortUpdatedAt:
		return "s.updated_at"
	default:
		return "lower(s.name)"
	}
}

func (s *Store) ListSourcesPage(ctx context.Context, in store.SourceListParams) ([]store.SourceListRow, int, error) {
	var args sqlArgs
	connShown := visibilityClause(&args, in.ConnectionVisibility, "c.id", "connection_role_bindings", "connection_id")
	if connShown == "" {
		connShown = "TRUE"
	}
	from := ` FROM (SELECT s.*, c.slug AS connection_slug, c.name AS connection_name,
			CASE WHEN ` + connShown + ` THEN coalesce(c.slug, '') ELSE '' END AS connection,
			CASE WHEN ` + connShown + ` THEN lower(coalesce(c.name, '')) ELSE '' END AS connection_sort
		FROM sources s LEFT JOIN connections c ON c.id = s.conn_id) s`
	where := whereSQL(
		visibilityClause(&args, in.Visibility, "s.id", "source_role_bindings", "source_id"),
		searchClause(&args, in.Search, "s.name", "s.slug", "s.kind", "s.description"),
		filterClause(in.Where),
		typeClause(&args, in.Type),
	)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.SourceListRow{}, 0, nil
	}

	query := `SELECT ` + sourceColumnsQualified + `, ` + etagColumn("s", "connection_slug", "connection_name", "connection", "connection_sort") + `, s.connection_slug, s.connection_name` + from +
		where +
		orderSQL(searchRank(&args, in.Search, "s.slug", "s.name"), orderColumn(in.OrderColumn, sourceSortColumn(in.Sort)), in.Desc, "s.id") +
		windowSQL(&args, in.Window)

	rows := []store.SourceListRow{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func typeClause(args *sqlArgs, sourceType string) string {
	if sourceType == "" {
		return ""
	}
	return "s.type = " + args.add(sourceType)
}

func (s *Store) GetSourceBySlug(ctx context.Context, slug string) (store.Source, error) {
	var src store.Source
	err := pgxscan.Get(ctx, s.q, &src,
		`SELECT `+sourceSelect+` FROM sources WHERE slug = $1`, slug)
	if err != nil {
		return store.Source{}, mapErr(err)
	}
	return src, nil
}

func (s *Store) GetSourceForUpdate(ctx context.Context, id int64) (store.Source, error) {
	var src store.Source
	err := pgxscan.Get(ctx, s.q, &src,
		`SELECT `+sourceSelect+` FROM sources WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return store.Source{}, mapErr(err)
	}
	return src, nil
}

func (s *Store) CreateSource(ctx context.Context, in store.CreateSourceParams) (store.Source, error) {
	var out store.Source
	err := pgxscan.Get(ctx, s.q, &out, `
		WITH s AS (
			INSERT INTO sources (
				kind, slug, name, description, time_column, date_column,
				uniq_column, severity_column, severity_rules, columns, transformers,
				renderers, default_chosen_columns, support_raw_query,
				execute_query_on_open, context_columns, conn_id, data, query_mode, type, managed_by
			) VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9::jsonb, $10::jsonb, $11::jsonb,
				$12::jsonb, $13::jsonb, $14,
				$15, $16::jsonb, $17, $18::jsonb, $19, $20, $25
			) RETURNING `+sourceSelect+`
		), limits AS (
			INSERT INTO guardrails (source_id, max_concurrent_per_user, timeout_ms, max_streams_per_user, max_stream_targets)
			SELECT id, $21, $22, $23, $24 FROM s
		)
		SELECT * FROM s`,
		in.Kind, in.Slug, in.Name, in.Description, in.TimeColumn, in.DateColumn,
		in.UniqColumn, in.SeverityColumn, nullableJSON(in.SeverityRules), string(in.Columns), string(in.Transformers),
		string(in.Renderers), string(in.DefaultChosenColumns), in.SupportRawQuery,
		in.ExecuteQueryOnOpen, string(in.ContextColumns), in.ConnectionID, string(in.Data), in.QueryMode, in.Type,
		store.DefaultSourceMaxConcurrentPerUser, store.DefaultQueryTimeoutMS,
		store.DefaultSourceMaxStreamsPerUser, store.DefaultSourceMaxStreamTargets, in.ManagedBy)
	if err != nil {
		return store.Source{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateSource(ctx context.Context, in store.UpdateSourceParams) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE sources SET
			slug = $2, name = $3, description = $4,
			time_column = $5, date_column = $6,
			severity_column = $7, severity_rules = $8::jsonb,
			columns = $9::jsonb, default_chosen_columns = $10::jsonb,
			execute_query_on_open = $11, conn_id = $12,
			data = $13::jsonb, context_columns = $14::jsonb, managed_by = $15, updated_at = now()
		WHERE id = $1
	`, in.ID, in.Slug, in.Name, in.Description,
		in.TimeColumn, in.DateColumn,
		in.SeverityColumn, nullableJSON(in.SeverityRules),
		string(in.Columns), string(in.DefaultChosenColumns),
		in.ExecuteQueryOnOpen, in.ConnectionID,
		string(in.Data), string(in.ContextColumns), in.ManagedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) CountScopeReferences(ctx context.Context, slug string) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `
		SELECT count(*) FROM sources
		WHERE kind IN ('clickhouse', 'starrocks') AND slug <> $1
			AND context_columns @> jsonb_build_object('scope', jsonb_build_array(jsonb_build_object('source', $1::text)))
	`, slug).Scan(&n)
	if err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

func (s *Store) DeleteSourceBySlug(ctx context.Context, slug string) error {
	var deleted int
	err := s.q.QueryRow(ctx, `
		WITH d AS (
			DELETE FROM sources WHERE slug = $1 RETURNING id
		), leases AS (
			DELETE FROM guardrail_leases WHERE source_id IN (SELECT id FROM d)
		), rates AS (
			DELETE FROM guardrail_rate_state WHERE source_id IN (SELECT id FROM d)
		)
		SELECT count(*) FROM d`, slug).Scan(&deleted)
	if err != nil {
		return mapErr(err)
	}
	if deleted == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) ListSourceRoleBindingsBySources(ctx context.Context, sourceIDs []int64) ([]store.SourceRoleBinding, error) {
	if len(sourceIDs) == 0 {
		return []store.SourceRoleBinding{}, nil
	}
	var rows []store.SourceRoleBinding
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, source_id, role
		FROM source_role_bindings
		WHERE source_id = ANY($1)
	`, sourceIDs); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) ListSourceRoleBindingsBySource(ctx context.Context, sourceID int64) ([]store.SourceRoleBinding, error) {
	var rows []store.SourceRoleBinding
	if err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT id, user_id, group_id, source_id, role
		FROM source_role_bindings
		WHERE source_id = $1
	`, sourceID); err != nil {
		return nil, mapErr(err)
	}
	return rows, nil
}

func (s *Store) GrantSourceRoleToUser(ctx context.Context, sourceID, userID int64, role string) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO source_role_bindings (user_id, source_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, userID, sourceID, role)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) GrantSourceRoleToGroup(ctx context.Context, sourceID, groupID int64, role string) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO source_role_bindings (group_id, source_id, role)
		VALUES ($1, $2, $3)
		ON CONFLICT DO NOTHING
	`, groupID, sourceID, role)
	if err != nil {
		return mapErr(err)
	}
	return nil
}

func (s *Store) RevokeSourceRoleFromUser(ctx context.Context, sourceID, userID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM source_role_bindings
		WHERE user_id = $1 AND source_id = $2 AND role = $3
	`, userID, sourceID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func (s *Store) RevokeSourceRoleFromGroup(ctx context.Context, sourceID, groupID int64, role string) (int, error) {
	tag, err := s.q.Exec(ctx, `
		DELETE FROM source_role_bindings
		WHERE group_id = $1 AND source_id = $2 AND role = $3
	`, groupID, sourceID, role)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(tag.RowsAffected()), nil
}

func nullableJSON(raw []byte) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return string(raw)
}

var _ = pgx.ErrNoRows
