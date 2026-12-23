package postgres

import (
	"context"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

var guardrailOverridesSQL = `
	SELECT o.connection_id, o.source_id, o.subject_id,
	       o.max_concurrent_per_user, o.rate_per_user_requests, o.rate_per_user_period_ms,
	       o.timeout_ms, o.max_time_range_ms, o.mcp_logs_max_rows, o.mcp_logs_max_bytes,
	       o.max_streams_per_user, o.max_stream_bytes_per_minute, o.max_stream_targets,
	       o.bypass_shared, o.created_at, o.updated_at, o.managed_by,
	       CASE WHEN o.connection_id IS NOT NULL THEN 'connection' ELSE 'source' END AS level,
	       coalesce(c.slug, s.slug) AS slug, coalesce(c.name, s.name) AS name,
	       u.username AS subject, u.kind AS subject_kind, ` + etagColumn("o") + `
	  FROM guardrail_overrides o
	  JOIN users u ON u.id = o.subject_id
	  LEFT JOIN connections c ON c.id = o.connection_id
	  LEFT JOIN sources s ON s.id = o.source_id`

func overrideOwnerClause(args *sqlArgs, owner store.GuardrailsOwner) (string, error) {
	col, id, err := ownerClause(owner)
	if err != nil {
		return "", err
	}
	return col + " = " + args.add(id), nil
}

func (s *Store) resetSubjectRate(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) error {
	_, err := s.q.Exec(ctx, `
		DELETE FROM guardrail_rate_state
		 WHERE subject_id = $3
		   AND ((connection_id = $1 AND source_id = 0) OR (connection_id = 0 AND source_id = $2))`,
		owner.ConnectionID, owner.SourceID, subjectID)
	return mapErr(err)
}

func orTrue(clause string) string {
	if clause == "" {
		return "TRUE"
	}
	return clause
}

func (s *Store) ListGuardrailOverridesPage(ctx context.Context, in store.GuardrailOverrideListParams) ([]store.GuardrailOverrideRow, int, error) {
	var args sqlArgs
	var clauses []string
	if in.Owner != (store.GuardrailsOwner{}) {
		c, err := overrideOwnerClause(&args, in.Owner)
		if err != nil {
			return nil, 0, err
		}
		clauses = append(clauses, c)
	}
	if in.SubjectID != 0 {
		clauses = append(clauses, "subject_id = "+args.add(in.SubjectID))
	}
	clauses = append(clauses, "((connection_id IS NOT NULL AND "+
		orTrue(visibilityClause(&args, in.ConnectionVisibility, "connection_id", "connection_role_bindings", "connection_id"))+
		") OR (source_id IS NOT NULL AND "+
		orTrue(visibilityClause(&args, in.SourceVisibility, "source_id", "source_role_bindings", "source_id"))+"))")
	if c := searchClause(&args, in.Search, "slug", "name", "subject"); c != "" {
		clauses = append(clauses, c)
	}
	clauses = append(clauses, filterClause(in.Where))
	where := whereSQL(clauses...)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM (`+guardrailOverridesSQL+`) x`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.GuardrailOverrideRow{}, 0, nil
	}
	rows := []store.GuardrailOverrideRow{}
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT * FROM (`+guardrailOverridesSQL+`) x`+where+` ORDER BY `+leadingOrder(in.OrderColumn, in.Desc)+`level ASC, slug ASC, subject ASC`+windowSQL(&args, in.Window),
		args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetGuardrailOverride(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) (store.GuardrailOverrideRow, error) {
	var args sqlArgs
	c, err := overrideOwnerClause(&args, owner)
	if err != nil {
		return store.GuardrailOverrideRow{}, err
	}
	var out store.GuardrailOverrideRow
	if err := pgxscan.Get(ctx, s.q, &out,
		`SELECT * FROM (`+guardrailOverridesSQL+`) x WHERE `+c+` AND subject_id = `+args.add(subjectID),
		args...); err != nil {
		return store.GuardrailOverrideRow{}, mapErr(err)
	}
	return out, nil
}

func overrideOwner(in store.GuardrailOverride) store.GuardrailsOwner {
	var owner store.GuardrailsOwner
	if in.ConnectionID != nil {
		owner.ConnectionID = *in.ConnectionID
	}
	if in.SourceID != nil {
		owner.SourceID = *in.SourceID
	}
	return owner
}

func (s *Store) CreateGuardrailOverride(ctx context.Context, in store.GuardrailOverride) (store.GuardrailOverrideRow, error) {
	owner := overrideOwner(in)
	if _, _, err := ownerClause(owner); err != nil {
		return store.GuardrailOverrideRow{}, err
	}
	if _, err := s.q.Exec(ctx, `
		INSERT INTO guardrail_overrides (connection_id, source_id, subject_id,
			max_concurrent_per_user, rate_per_user_requests, rate_per_user_period_ms,
			timeout_ms, max_time_range_ms, bypass_shared, mcp_logs_max_rows, mcp_logs_max_bytes,
			max_streams_per_user, max_stream_bytes_per_minute, max_stream_targets, managed_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		in.ConnectionID, in.SourceID, in.SubjectID,
		in.MaxConcurrentPerUser, in.RatePerUserRequests, in.RatePerUserPeriodMS,
		in.TimeoutMS, in.MaxTimeRangeMS, in.BypassShared, in.MCPLogsMaxRows, in.MCPLogsMaxBytes,
		in.MaxStreamsPerUser, in.MaxStreamBytesPerMin, in.MaxStreamTargets, in.ManagedBy); err != nil {
		return store.GuardrailOverrideRow{}, mapErr(err)
	}
	if err := s.resetSubjectRate(ctx, owner, in.SubjectID); err != nil {
		return store.GuardrailOverrideRow{}, err
	}
	return s.GetGuardrailOverride(ctx, owner, in.SubjectID)
}

func (s *Store) UpdateGuardrailOverride(ctx context.Context, in store.GuardrailOverride) (store.GuardrailOverrideRow, error) {
	owner := overrideOwner(in)
	col, id, err := ownerClause(owner)
	if err != nil {
		return store.GuardrailOverrideRow{}, err
	}
	tag, err := s.q.Exec(ctx, `
		UPDATE guardrail_overrides SET
			max_concurrent_per_user = $3, rate_per_user_requests = $4, rate_per_user_period_ms = $5,
			timeout_ms = $6, max_time_range_ms = $7, bypass_shared = $8,
			mcp_logs_max_rows = $9, mcp_logs_max_bytes = $10,
			max_streams_per_user = $11, max_stream_bytes_per_minute = $12, max_stream_targets = $13,
			managed_by = $14, updated_at = now()
		WHERE `+col+` = $1 AND subject_id = $2`,
		id, in.SubjectID,
		in.MaxConcurrentPerUser, in.RatePerUserRequests, in.RatePerUserPeriodMS,
		in.TimeoutMS, in.MaxTimeRangeMS, in.BypassShared, in.MCPLogsMaxRows, in.MCPLogsMaxBytes,
		in.MaxStreamsPerUser, in.MaxStreamBytesPerMin, in.MaxStreamTargets, in.ManagedBy)
	if err != nil {
		return store.GuardrailOverrideRow{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.GuardrailOverrideRow{}, store.ErrNotFound
	}
	if err := s.resetSubjectRate(ctx, owner, in.SubjectID); err != nil {
		return store.GuardrailOverrideRow{}, err
	}
	return s.GetGuardrailOverride(ctx, owner, in.SubjectID)
}

func (s *Store) DeleteGuardrailOverride(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) error {
	col, id, err := ownerClause(owner)
	if err != nil {
		return err
	}
	tag, err := s.q.Exec(ctx, `DELETE FROM guardrail_overrides WHERE `+col+` = $1 AND subject_id = $2`, id, subjectID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return s.resetSubjectRate(ctx, owner, subjectID)
}

func (s *Store) LockGuardrailOverride(ctx context.Context, owner store.GuardrailsOwner, subjectID int64) error {
	col, id, err := ownerClause(owner)
	if err != nil {
		return err
	}
	var one int
	return mapErr(s.q.QueryRow(ctx,
		`SELECT 1 FROM guardrail_overrides WHERE `+col+` = $1 AND subject_id = $2 FOR UPDATE`, id, subjectID).Scan(&one))
}
