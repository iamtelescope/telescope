package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

const systemGuardrailsColumns = `api_rate_requests, api_rate_period_ms, mcp_rate_requests, mcp_rate_period_ms, updated_at, managed_by`

func (s *Store) GetSystemGuardrails(ctx context.Context) (store.SystemGuardrails, error) {
	var out store.SystemGuardrails
	if err := pgxscan.Get(ctx, s.q, &out, `SELECT `+systemGuardrailsColumns+`, `+etagColumn("system_guardrails")+` FROM system_guardrails`); err != nil {
		return store.SystemGuardrails{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) LockSystemGuardrails(ctx context.Context) error {
	var one int
	return mapErr(s.q.QueryRow(ctx, `SELECT 1 FROM system_guardrails FOR UPDATE`).Scan(&one))
}

func (s *Store) UpdateSystemGuardrails(ctx context.Context, in store.SystemGuardrails) (store.SystemGuardrails, error) {
	var out store.SystemGuardrails
	err := pgxscan.Get(ctx, s.q, &out, `
		UPDATE system_guardrails SET
			api_rate_requests = $1, api_rate_period_ms = $2,
			mcp_rate_requests = $3, mcp_rate_period_ms = $4, managed_by = $5, updated_at = now()
		RETURNING `+systemGuardrailsColumns+`, `+etagColumn("system_guardrails"),
		in.APIRateRequests, in.APIRatePeriodMS, in.MCPRateRequests, in.MCPRatePeriodMS, in.ManagedBy)
	if err != nil {
		return store.SystemGuardrails{}, mapErr(err)
	}
	return out, nil
}

var systemOverridesSQL = `
	SELECT o.subject_id, o.api_rate_requests, o.api_rate_period_ms,
	       o.mcp_rate_requests, o.mcp_rate_period_ms, o.created_at, o.updated_at, o.managed_by,
	       u.username AS subject, u.kind AS subject_kind, ` + etagColumn("o") + `
	  FROM system_guardrail_overrides o
	  JOIN users u ON u.id = o.subject_id`

func (s *Store) ListSystemGuardrailOverridesPage(ctx context.Context, in store.SystemGuardrailOverrideListParams) ([]store.SystemGuardrailOverrideRow, int, error) {
	var args sqlArgs
	var clauses []string
	if c := searchClause(&args, in.Search, "subject"); c != "" {
		clauses = append(clauses, c)
	}
	clauses = append(clauses, filterClause(in.Where))
	where := whereSQL(clauses...)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM (`+systemOverridesSQL+`) x`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.SystemGuardrailOverrideRow{}, 0, nil
	}
	rows := []store.SystemGuardrailOverrideRow{}
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT * FROM (`+systemOverridesSQL+`) x`+where+` ORDER BY `+leadingOrder(in.OrderColumn, in.Desc)+`subject ASC`+windowSQL(&args, in.Window),
		args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetSystemGuardrailOverride(ctx context.Context, subjectID int64) (store.SystemGuardrailOverrideRow, error) {
	var out store.SystemGuardrailOverrideRow
	if err := pgxscan.Get(ctx, s.q, &out, `SELECT * FROM (`+systemOverridesSQL+`) x WHERE subject_id = $1`, subjectID); err != nil {
		return store.SystemGuardrailOverrideRow{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) LockSystemGuardrailOverride(ctx context.Context, subjectID int64) error {
	var one int
	return mapErr(s.q.QueryRow(ctx,
		`SELECT 1 FROM system_guardrail_overrides WHERE subject_id = $1 FOR UPDATE`, subjectID).Scan(&one))
}

func (s *Store) resetSystemRate(ctx context.Context, subjectID int64) error {
	_, err := s.q.Exec(ctx, `DELETE FROM system_rate_state WHERE subject_id = $1`, subjectID)
	return mapErr(err)
}

func (s *Store) CreateSystemGuardrailOverride(ctx context.Context, in store.SystemGuardrailOverride) (store.SystemGuardrailOverrideRow, error) {
	if _, err := s.q.Exec(ctx, `
		INSERT INTO system_guardrail_overrides (subject_id,
			api_rate_requests, api_rate_period_ms, mcp_rate_requests, mcp_rate_period_ms, managed_by)
		VALUES ($1, $2, $3, $4, $5, $6)`,
		in.SubjectID, in.APIRateRequests, in.APIRatePeriodMS, in.MCPRateRequests, in.MCPRatePeriodMS, in.ManagedBy); err != nil {
		return store.SystemGuardrailOverrideRow{}, mapErr(err)
	}
	if err := s.resetSystemRate(ctx, in.SubjectID); err != nil {
		return store.SystemGuardrailOverrideRow{}, err
	}
	return s.GetSystemGuardrailOverride(ctx, in.SubjectID)
}

func (s *Store) UpdateSystemGuardrailOverride(ctx context.Context, in store.SystemGuardrailOverride) (store.SystemGuardrailOverrideRow, error) {
	tag, err := s.q.Exec(ctx, `
		UPDATE system_guardrail_overrides SET
			api_rate_requests = $2, api_rate_period_ms = $3,
			mcp_rate_requests = $4, mcp_rate_period_ms = $5, managed_by = $6, updated_at = now()
		WHERE subject_id = $1`,
		in.SubjectID, in.APIRateRequests, in.APIRatePeriodMS, in.MCPRateRequests, in.MCPRatePeriodMS, in.ManagedBy)
	if err != nil {
		return store.SystemGuardrailOverrideRow{}, mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.SystemGuardrailOverrideRow{}, store.ErrNotFound
	}
	if err := s.resetSystemRate(ctx, in.SubjectID); err != nil {
		return store.SystemGuardrailOverrideRow{}, err
	}
	return s.GetSystemGuardrailOverride(ctx, in.SubjectID)
}

func (s *Store) DeleteSystemGuardrailOverride(ctx context.Context, subjectID int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM system_guardrail_overrides WHERE subject_id = $1`, subjectID)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return s.resetSystemRate(ctx, subjectID)
}

func systemRateColumns(operation string) (string, string, error) {
	switch operation {
	case store.SystemOperationAPI:
		return "api_rate_requests", "api_rate_period_ms", nil
	case store.SystemOperationMCP:
		return "mcp_rate_requests", "mcp_rate_period_ms", nil
	default:
		return "", "", fmt.Errorf("postgres: unknown system operation %q", operation)
	}
}

const acquireSystemCallSQL = `
	WITH eff AS (
		SELECT NULLIF(coalesce(o.%[1]s, g.%[1]s), 0) AS requests,
		       NULLIF(coalesce(o.%[2]s, g.%[2]s), 0) AS period_ms
		  FROM system_guardrails g
		  LEFT JOIN system_guardrail_overrides o ON o.subject_id = $2
	), prev AS (
		SELECT tat FROM system_rate_state WHERE operation = $1 AND subject_id = $2
	), upd AS (
		INSERT INTO system_rate_state AS r (operation, subject_id, tat)
		SELECT $1, $2, statement_timestamp() + (eff.period_ms::float8 / eff.requests) * interval '1 millisecond'
		  FROM eff
		 WHERE eff.requests IS NOT NULL
		ON CONFLICT (operation, subject_id) DO UPDATE
		   SET tat = greatest(r.tat, statement_timestamp()) + (EXCLUDED.tat - statement_timestamp())
		 WHERE greatest(r.tat, statement_timestamp()) + (EXCLUDED.tat - statement_timestamp())
		       <= statement_timestamp() + (SELECT period_ms FROM eff) * interval '1 millisecond'
		RETURNING tat
	)
	SELECT eff.requests, eff.period_ms,
	       EXISTS (SELECT 1 FROM upd),
	       extract(epoch FROM (SELECT tat FROM prev) - statement_timestamp())::float8 * 1e6
	  FROM eff`

func (s *Store) AcquireSystemCall(ctx context.Context, operation string, subjectID int64) (*store.SystemRateRejection, error) {
	requestsCol, periodCol, err := systemRateColumns(operation)
	if err != nil {
		return nil, err
	}
	var requests *int
	var periodMS *int64
	var ok bool
	var backlogMicros *float64
	if err := s.q.QueryRow(ctx, fmt.Sprintf(acquireSystemCallSQL, requestsCol, periodCol), operation, subjectID).
		Scan(&requests, &periodMS, &ok, &backlogMicros); err != nil {
		return nil, mapErr(err)
	}
	if requests == nil || periodMS == nil || ok {
		return nil, nil
	}
	period := time.Duration(*periodMS) * time.Millisecond
	emission := period / time.Duration(*requests)
	var backlog time.Duration
	if backlogMicros != nil {
		backlog = time.Duration(*backlogMicros * float64(time.Microsecond))
	}
	return &store.SystemRateRejection{
		Limit:      *requests,
		Period:     period,
		RetryAfter: max(backlog-(period-emission), 0),
	}, nil
}

func (s *Store) GetSystemQuota(ctx context.Context, subjectID int64) (store.SystemQuotaRow, error) {
	var out store.SystemQuotaRow
	err := s.q.QueryRow(ctx, `
		SELECT statement_timestamp(),
		       NULLIF(coalesce(o.api_rate_requests, g.api_rate_requests), 0),
		       NULLIF(coalesce(o.api_rate_period_ms, g.api_rate_period_ms), 0),
		       o.api_rate_requests IS NOT NULL,
		       (SELECT tat FROM system_rate_state WHERE operation = 'api' AND subject_id = $1),
		       NULLIF(coalesce(o.mcp_rate_requests, g.mcp_rate_requests), 0),
		       NULLIF(coalesce(o.mcp_rate_period_ms, g.mcp_rate_period_ms), 0),
		       o.mcp_rate_requests IS NOT NULL,
		       (SELECT tat FROM system_rate_state WHERE operation = 'mcp' AND subject_id = $1)
		  FROM system_guardrails g
		  LEFT JOIN system_guardrail_overrides o ON o.subject_id = $1`, subjectID).
		Scan(&out.Now,
			&out.APIRateRequests, &out.APIRatePeriodMS, &out.APIPersonal, &out.APITat,
			&out.MCPRateRequests, &out.MCPRatePeriodMS, &out.MCPPersonal, &out.MCPTat)
	if err != nil {
		return store.SystemQuotaRow{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) GetSystemSettings(ctx context.Context) (store.SystemSettings, error) {
	var out store.SystemSettings
	if err := pgxscan.Get(ctx, s.q, &out, `SELECT mcp_access, updated_at, managed_by, `+etagColumn("system_settings")+` FROM system_settings`); err != nil {
		return store.SystemSettings{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) LockSystemSettings(ctx context.Context) error {
	var one int
	return mapErr(s.q.QueryRow(ctx, `SELECT 1 FROM system_settings FOR UPDATE`).Scan(&one))
}

func (s *Store) UpdateSystemSettings(ctx context.Context, in store.SystemSettings) (store.SystemSettings, error) {
	var out store.SystemSettings
	if err := pgxscan.Get(ctx, s.q, &out,
		`UPDATE system_settings SET mcp_access = $1, managed_by = $2, updated_at = now() RETURNING mcp_access, updated_at, managed_by, `+etagColumn("system_settings"),
		in.MCPAccess, in.ManagedBy); err != nil {
		return store.SystemSettings{}, mapErr(err)
	}
	return out, nil
}
