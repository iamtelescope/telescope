package postgres

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"

	"github.com/iamtelescope/telescope/internal/store"
)

const (
	guardrailsColumns = `connection_id, source_id, max_concurrent, max_concurrent_per_user,
		rate_requests, rate_period_ms, rate_per_user_requests, rate_per_user_period_ms,
		timeout_ms, max_time_range_ms, mcp_logs_max_rows, mcp_logs_max_bytes,
		max_streams, max_streams_per_user, max_stream_bytes_per_minute, max_stream_targets, updated_at, managed_by`

	queryLeaseGrace = 30 * time.Second

	queryLimitsKey  = "query-limits"
	streamLimitsKey = "stream-limits"
)

var errQueryRejected = errors.New("postgres: query rejected")

func ownerClause(owner store.GuardrailsOwner) (string, int64, error) {
	switch {
	case owner.ConnectionID != 0 && owner.SourceID == 0:
		return "connection_id", owner.ConnectionID, nil
	case owner.SourceID != 0 && owner.ConnectionID == 0:
		return "source_id", owner.SourceID, nil
	default:
		return "", 0, fmt.Errorf("postgres: guardrails owner must name exactly one of connection and source, got %+v", owner)
	}
}

func (s *Store) GetGuardrails(ctx context.Context, owner store.GuardrailsOwner) (store.Guardrails, error) {
	col, id, err := ownerClause(owner)
	if err != nil {
		return store.Guardrails{}, err
	}
	var out store.Guardrails
	if err := pgxscan.Get(ctx, s.q, &out,
		`SELECT `+guardrailsColumns+`, `+etagColumn("guardrails")+` FROM guardrails WHERE `+col+` = $1`, id); err != nil {
		return store.Guardrails{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateGuardrails(ctx context.Context, in store.Guardrails) (store.Guardrails, error) {
	var owner store.GuardrailsOwner
	if in.ConnectionID != nil {
		owner.ConnectionID = *in.ConnectionID
	}
	if in.SourceID != nil {
		owner.SourceID = *in.SourceID
	}
	col, id, err := ownerClause(owner)
	if err != nil {
		return store.Guardrails{}, err
	}
	var out store.Guardrails
	err = pgxscan.Get(ctx, s.q, &out, `
		UPDATE guardrails SET
			max_concurrent = $2, max_concurrent_per_user = $3,
			rate_requests = $4, rate_period_ms = $5,
			rate_per_user_requests = $6, rate_per_user_period_ms = $7,
			timeout_ms = $8, max_time_range_ms = $9,
			mcp_logs_max_rows = $10, mcp_logs_max_bytes = $11,
			max_streams = $12, max_streams_per_user = $13,
			max_stream_bytes_per_minute = $14, max_stream_targets = $15, managed_by = $16, updated_at = now()
		WHERE `+col+` = $1
		RETURNING `+guardrailsColumns+`, `+etagColumn("guardrails"),
		id, in.MaxConcurrent, in.MaxConcurrentPerUser,
		in.RateRequests, in.RatePeriodMS,
		in.RatePerUserRequests, in.RatePerUserPeriodMS,
		in.TimeoutMS, in.MaxTimeRangeMS, in.MCPLogsMaxRows, in.MCPLogsMaxBytes,
		in.MaxStreams, in.MaxStreamsPerUser, in.MaxStreamBytesPerMin, in.MaxStreamTargets, in.ManagedBy)
	if err != nil {
		return store.Guardrails{}, mapErr(err)
	}
	return out, nil
}

type concurrencyCheck struct {
	level   store.GuardrailLevel
	counter store.GuardrailCounter
	limit   int
	lockKey int64
}

type rateCheck struct {
	level        store.GuardrailLevel
	counter      store.GuardrailCounter
	connectionID int64
	sourceID     int64
	subjectID    int64
	requests     int
	period       time.Duration
	countOnly    bool
}

func (r rateCheck) emission() time.Duration {
	return r.period / time.Duration(r.requests)
}

func advisoryKey(kind string, level store.GuardrailLevel, entityID, subjectID int64) int64 {
	h := fnv.New64a()
	fmt.Fprintf(h, "%s:%s:%d:%d", kind, level, entityID, subjectID)
	return int64(h.Sum64())
}

type leaseIDs struct {
	connectionID int64
	sourceID     int64
	subjectID    int64
}

type limitPair struct {
	conn        *int
	connPerUser *int
	src         *int
	srcPerUser  *int
}

func concurrencyChecks(kind string, conn, src store.Guardrails, ids leaseIDs, all, perUser store.GuardrailCounter, limits limitPair) []concurrencyCheck {
	var conc []concurrencyCheck
	add := func(level store.GuardrailLevel, counter store.GuardrailCounter, limit *int, entityID, subjectID int64) {
		if limit != nil {
			conc = append(conc, concurrencyCheck{level, counter, *limit, advisoryKey(kind, level, entityID, subjectID)})
		}
	}
	if !conn.BypassShared {
		add(store.GuardrailLevelConnection, all, limits.conn, ids.connectionID, 0)
	}
	add(store.GuardrailLevelConnection, perUser, limits.connPerUser, ids.connectionID, ids.subjectID)
	if !src.BypassShared {
		add(store.GuardrailLevelSource, all, limits.src, ids.sourceID, 0)
	}
	add(store.GuardrailLevelSource, perUser, limits.srcPerUser, ids.sourceID, ids.subjectID)
	return conc
}

func rateChecks(conn, src store.Guardrails, ids leaseIDs) []rateCheck {
	var rates []rateCheck
	add := func(level store.GuardrailLevel, counter store.GuardrailCounter, requests *int, periodMS *int64, connectionID, sourceID, subjectID int64, countOnly bool) {
		if requests != nil && periodMS != nil {
			rates = append(rates, rateCheck{level, counter, connectionID, sourceID, subjectID, *requests, time.Duration(*periodMS) * time.Millisecond, countOnly})
		}
	}
	add(store.GuardrailLevelConnection, store.GuardrailCounterRate, conn.RateRequests, conn.RatePeriodMS, ids.connectionID, 0, 0, conn.BypassShared)
	add(store.GuardrailLevelConnection, store.GuardrailCounterRatePerUser, conn.RatePerUserRequests, conn.RatePerUserPeriodMS, ids.connectionID, 0, ids.subjectID, false)
	add(store.GuardrailLevelSource, store.GuardrailCounterRate, src.RateRequests, src.RatePeriodMS, 0, ids.sourceID, 0, src.BypassShared)
	add(store.GuardrailLevelSource, store.GuardrailCounterRatePerUser, src.RatePerUserRequests, src.RatePerUserPeriodMS, 0, ids.sourceID, ids.subjectID, false)
	return rates
}

func queryChecks(conn, src store.Guardrails, in store.AcquireQueryParams) ([]concurrencyCheck, []rateCheck) {
	ids := leaseIDs{in.ConnectionID, in.SourceID, in.SubjectID}
	conc := concurrencyChecks(queryLimitsKey, conn, src, ids,
		store.GuardrailCounterConcurrent, store.GuardrailCounterConcurrentPerUser,
		limitPair{conn.MaxConcurrent, conn.MaxConcurrentPerUser, src.MaxConcurrent, src.MaxConcurrentPerUser})
	return conc, rateChecks(conn, src, ids)
}

func streamChecks(conn, src store.Guardrails, in store.AcquireStreamParams) ([]concurrencyCheck, []rateCheck) {
	ids := leaseIDs{in.ConnectionID, in.SourceID, in.SubjectID}
	conc := concurrencyChecks(streamLimitsKey, conn, src, ids,
		store.GuardrailCounterStreams, store.GuardrailCounterStreamsPerUser,
		limitPair{conn.MaxStreams, conn.MaxStreamsPerUser, src.MaxStreams, src.MaxStreamsPerUser})
	return conc, rateChecks(conn, src, ids)
}

func micros(d time.Duration) float64 {
	return float64(d) / float64(time.Microsecond)
}

const effectiveGuardrailsSQL = `
	SELECT l.connection_id, l.source_id, l.max_concurrent,
	       NULLIF(coalesce(o.max_concurrent_per_user, l.max_concurrent_per_user), 0) AS max_concurrent_per_user,
	       l.rate_requests, l.rate_period_ms,
	       NULLIF(coalesce(o.rate_per_user_requests, l.rate_per_user_requests), 0) AS rate_per_user_requests,
	       NULLIF(coalesce(o.rate_per_user_period_ms, l.rate_per_user_period_ms), 0) AS rate_per_user_period_ms,
	       coalesce(o.timeout_ms, l.timeout_ms) AS timeout_ms,
	       NULLIF(coalesce(o.max_time_range_ms, l.max_time_range_ms), 0) AS max_time_range_ms,
	       coalesce(o.mcp_logs_max_rows, l.mcp_logs_max_rows) AS mcp_logs_max_rows,
	       coalesce(o.mcp_logs_max_bytes, l.mcp_logs_max_bytes) AS mcp_logs_max_bytes,
	       l.max_streams,
	       NULLIF(coalesce(o.max_streams_per_user, l.max_streams_per_user), 0) AS max_streams_per_user,
	       NULLIF(coalesce(o.max_stream_bytes_per_minute, l.max_stream_bytes_per_minute), 0) AS max_stream_bytes_per_minute,
	       NULLIF(coalesce(o.max_stream_targets, l.max_stream_targets), 0) AS max_stream_targets,
	       l.updated_at,
	       coalesce(o.bypass_shared, FALSE) AS bypass_shared,
	       o.subject_id IS NOT NULL AS has_override
	  FROM guardrails l
	  LEFT JOIN guardrail_overrides o
	         ON o.subject_id = $3
	        AND (o.connection_id = l.connection_id OR o.source_id = l.source_id)
	 WHERE l.connection_id = $1 OR l.source_id = $2`

func (s *Store) guardrailsPair(ctx context.Context, connectionID, sourceID, subjectID int64) (store.Guardrails, store.Guardrails, error) {
	var rows []store.Guardrails
	if err := pgxscan.Select(ctx, s.q, &rows, effectiveGuardrailsSQL, connectionID, sourceID, subjectID); err != nil {
		return store.Guardrails{}, store.Guardrails{}, mapErr(err)
	}
	var conn, src *store.Guardrails
	for i := range rows {
		if rows[i].ConnectionID != nil {
			conn = &rows[i]
		} else {
			src = &rows[i]
		}
	}
	if conn == nil || src == nil {
		return store.Guardrails{}, store.Guardrails{}, fmt.Errorf("postgres: guardrails missing for connection %d / source %d: %w", connectionID, sourceID, store.ErrNotFound)
	}
	return *conn, *src, nil
}

func (s *Store) GetEffectiveGuardrails(ctx context.Context, connectionID, sourceID, subjectID int64) (store.Guardrails, store.Guardrails, error) {
	return s.guardrailsPair(ctx, connectionID, sourceID, subjectID)
}

const countLeasesSQL = `
	SELECT count(*) FILTER (WHERE expires_at > statement_timestamp() AND (operation = 'tail') = $4),
	       count(*) FILTER (WHERE expires_at > statement_timestamp() AND (operation = 'tail') = $4 AND subject_id = $3),
	       count(*) FILTER (WHERE expires_at > statement_timestamp() AND (operation = 'tail') = $4 AND source_id = $2),
	       count(*) FILTER (WHERE expires_at > statement_timestamp() AND (operation = 'tail') = $4 AND source_id = $2 AND subject_id = $3),
	       count(*) FILTER (WHERE expires_at <= statement_timestamp())
	  FROM guardrail_leases
	 WHERE connection_id = $1`

const gcraSQL = `
	INSERT INTO guardrail_rate_state AS r (connection_id, source_id, subject_id, tat)
	VALUES ($1, $2, $3, statement_timestamp() + $4::float8 * interval '1 microsecond')
	ON CONFLICT (connection_id, source_id, subject_id) DO UPDATE
	   SET tat = greatest(r.tat, statement_timestamp()) + $4::float8 * interval '1 microsecond'
	 WHERE greatest(r.tat, statement_timestamp()) + $4::float8 * interval '1 microsecond'
	       <= statement_timestamp() + $5::float8 * interval '1 microsecond'
	RETURNING tat`

const gcraCountOnlySQL = `
	INSERT INTO guardrail_rate_state AS r (connection_id, source_id, subject_id, tat)
	VALUES ($1, $2, $3, statement_timestamp() + $4::float8 * interval '1 microsecond')
	ON CONFLICT (connection_id, source_id, subject_id) DO UPDATE
	   SET tat = least(greatest(r.tat, statement_timestamp()) + $4::float8 * interval '1 microsecond',
	                   statement_timestamp() + $5::float8 * interval '1 microsecond')
	RETURNING tat`

const insertLeaseSQL = `
	INSERT INTO guardrail_leases (connection_id, source_id, subject_id, token_slug, operation, started_at, expires_at)
	VALUES ($1, $2, $3, $4, $5, statement_timestamp(), statement_timestamp() + $6::float8 * interval '1 microsecond')
	RETURNING id`

type leaseSpec struct {
	ids       leaseIDs
	conc      []concurrencyCheck
	rates     []rateCheck
	stream    bool
	tokenSlug *string
	operation string
	ttl       time.Duration
}

func (s *Store) takeLease(ctx context.Context, spec leaseSpec) (int64, *store.GuardrailRejection, error) {
	b := &pgx.Batch{}
	for _, c := range spec.conc {
		b.Queue(`SELECT pg_advisory_xact_lock($1)`, c.lockKey)
	}
	if len(spec.conc) > 0 {
		b.Queue(countLeasesSQL, spec.ids.connectionID, spec.ids.sourceID, spec.ids.subjectID, spec.stream)
	}
	for _, r := range spec.rates {
		sql := gcraSQL
		if r.countOnly {
			sql = gcraCountOnlySQL
		}
		b.Queue(sql, r.connectionID, r.sourceID, r.subjectID, micros(r.emission()), micros(r.period))
	}
	b.Queue(insertLeaseSQL, spec.ids.connectionID, spec.ids.sourceID, spec.ids.subjectID, spec.tokenSlug, spec.operation, micros(spec.ttl))

	var id int64
	var counts store.GuardrailCounts
	var expired int
	rateOK := make([]bool, len(spec.rates))
	if err := func() error {
		br := s.q.SendBatch(ctx, b)
		defer br.Close()
		for range spec.conc {
			if _, err := br.Exec(); err != nil {
				return err
			}
		}
		if len(spec.conc) > 0 {
			if err := br.QueryRow().Scan(&counts.ConnectionAll, &counts.ConnectionUser, &counts.SourceAll, &counts.SourceUser, &expired); err != nil {
				return err
			}
		}
		for i := range spec.rates {
			var tat time.Time
			err := br.QueryRow().Scan(&tat)
			switch {
			case err == nil:
				rateOK[i] = true
			case errors.Is(err, pgx.ErrNoRows):
			default:
				return err
			}
		}
		if err := br.QueryRow().Scan(&id); err != nil {
			return err
		}
		return br.Close()
	}(); err != nil {
		return 0, nil, mapErr(err)
	}

	for _, c := range spec.conc {
		if used := countFor(counts, c.level, c.counter); used >= c.limit {
			return 0, &store.GuardrailRejection{Level: c.level, Counter: c.counter, Limit: c.limit}, nil
		}
	}
	for i, r := range spec.rates {
		if rateOK[i] {
			continue
		}
		retry, err := s.rateRetryAfter(ctx, r)
		if err != nil {
			return 0, nil, err
		}
		return 0, &store.GuardrailRejection{Level: r.level, Counter: r.counter, Limit: r.requests, Period: r.period, RetryAfter: retry}, nil
	}
	if expired > 0 {
		if _, err := s.q.Exec(ctx,
			`DELETE FROM guardrail_leases WHERE connection_id = $1 AND expires_at <= statement_timestamp()`,
			spec.ids.connectionID); err != nil {
			return 0, nil, mapErr(err)
		}
	}
	return id, nil, nil
}

func (s *Store) AcquireQuery(ctx context.Context, in store.AcquireQueryParams) (store.QueryLease, *store.GuardrailRejection, error) {
	var lease store.QueryLease
	var rejection *store.GuardrailRejection
	err := s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		conn, src, err := ps.guardrailsPair(ctx, in.ConnectionID, in.SourceID, in.SubjectID)
		if err != nil {
			return err
		}
		timeout, timeoutLevel := time.Duration(conn.TimeoutMS)*time.Millisecond, store.GuardrailLevelConnection
		if src.TimeoutMS < conn.TimeoutMS {
			timeout, timeoutLevel = time.Duration(src.TimeoutMS)*time.Millisecond, store.GuardrailLevelSource
		}
		if level, maxRange, ok := strictestTimeRange(conn, src); ok && in.Window > maxRange {
			rejection = &store.GuardrailRejection{Level: level, Counter: store.GuardrailCounterMaxTimeRange, Period: maxRange}
			return errQueryRejected
		}
		conc, rates := queryChecks(conn, src, in)
		id, rej, err := ps.takeLease(ctx, leaseSpec{
			ids:       leaseIDs{in.ConnectionID, in.SourceID, in.SubjectID},
			conc:      conc,
			rates:     rates,
			tokenSlug: in.TokenSlug,
			operation: in.Operation,
			ttl:       timeout + queryLeaseGrace,
		})
		if err != nil {
			return err
		}
		if rej != nil {
			rejection = rej
			return errQueryRejected
		}
		lease.ID, lease.Timeout, lease.TimeoutLevel = id, timeout, timeoutLevel
		return nil
	})
	if errors.Is(err, errQueryRejected) {
		return store.QueryLease{}, rejection, nil
	}
	if err != nil {
		return store.QueryLease{}, nil, err
	}
	return lease, nil, nil
}

func (s *Store) AcquireStream(ctx context.Context, in store.AcquireStreamParams) (store.StreamLease, *store.GuardrailRejection, error) {
	if in.TTL <= 0 {
		return store.StreamLease{}, nil, fmt.Errorf("postgres: a stream lease needs a TTL, got %s", in.TTL)
	}
	var lease store.StreamLease
	var rejection *store.GuardrailRejection
	err := s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		conn, src, err := ps.guardrailsPair(ctx, in.ConnectionID, in.SourceID, in.SubjectID)
		if err != nil {
			return err
		}
		if level, maxRange, ok := strictestTimeRange(conn, src); ok && in.Window > maxRange {
			rejection = &store.GuardrailRejection{Level: level, Counter: store.GuardrailCounterMaxTimeRange, Period: maxRange}
			return errQueryRejected
		}
		conc, rates := streamChecks(conn, src, in)
		id, rej, err := ps.takeLease(ctx, leaseSpec{
			ids:       leaseIDs{in.ConnectionID, in.SourceID, in.SubjectID},
			conc:      conc,
			rates:     rates,
			stream:    true,
			tokenSlug: in.TokenSlug,
			operation: store.StreamOperation,
			ttl:       in.TTL,
		})
		if err != nil {
			return err
		}
		if rej != nil {
			rejection = rej
			return errQueryRejected
		}
		lease = store.StreamLease{ID: id, Connection: conn, Source: src}
		return nil
	})
	if errors.Is(err, errQueryRejected) {
		return store.StreamLease{}, rejection, nil
	}
	if err != nil {
		return store.StreamLease{}, nil, err
	}
	return lease, nil, nil
}

func (s *Store) RenewStreamLease(ctx context.Context, leaseID int64, ttl time.Duration) (bool, error) {
	tag, err := s.q.Exec(ctx, `
		UPDATE guardrail_leases
		   SET expires_at = statement_timestamp() + $3::float8 * interval '1 microsecond'
		 WHERE id = $1 AND operation = $2 AND expires_at > statement_timestamp()`,
		leaseID, store.StreamOperation, micros(ttl))
	if err != nil {
		return false, mapErr(err)
	}
	return tag.RowsAffected() > 0, nil
}

func strictestTimeRange(conn, src store.Guardrails) (store.GuardrailLevel, time.Duration, bool) {
	switch {
	case conn.MaxTimeRangeMS != nil && (src.MaxTimeRangeMS == nil || *conn.MaxTimeRangeMS <= *src.MaxTimeRangeMS):
		return store.GuardrailLevelConnection, time.Duration(*conn.MaxTimeRangeMS) * time.Millisecond, true
	case src.MaxTimeRangeMS != nil:
		return store.GuardrailLevelSource, time.Duration(*src.MaxTimeRangeMS) * time.Millisecond, true
	default:
		return "", 0, false
	}
}

func countFor(c store.GuardrailCounts, level store.GuardrailLevel, counter store.GuardrailCounter) int {
	perUser := counter == store.GuardrailCounterConcurrentPerUser || counter == store.GuardrailCounterStreamsPerUser
	switch {
	case level == store.GuardrailLevelConnection && !perUser:
		return c.ConnectionAll
	case level == store.GuardrailLevelConnection:
		return c.ConnectionUser
	case !perUser:
		return c.SourceAll
	default:
		return c.SourceUser
	}
}

func (s *Store) rateRetryAfter(ctx context.Context, r rateCheck) (time.Duration, error) {
	var backlogMicros float64
	err := s.q.QueryRow(ctx, `
		SELECT extract(epoch FROM tat - statement_timestamp())::float8 * 1e6
		  FROM guardrail_rate_state
		 WHERE connection_id = $1 AND source_id = $2 AND subject_id = $3`,
		r.connectionID, r.sourceID, r.subjectID).Scan(&backlogMicros)
	if err != nil {
		return 0, mapErr(err)
	}
	backlog := time.Duration(backlogMicros * float64(time.Microsecond))
	return max(backlog-(r.period-r.emission()), 0), nil
}

func (s *Store) ReleaseQuery(ctx context.Context, leaseID int64) error {
	_, err := s.q.Exec(ctx, `DELETE FROM guardrail_leases WHERE id = $1`, leaseID)
	return mapErr(err)
}

func (s *Store) CountRunningQueries(ctx context.Context, connectionID int64, sourceID *int64) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `
		SELECT count(*) FROM guardrail_leases
		 WHERE connection_id = $1 AND ($2::bigint IS NULL OR source_id = $2)
		   AND operation <> $3 AND expires_at > statement_timestamp()`, connectionID, sourceID, store.StreamOperation).Scan(&n)
	return n, err
}

func (s *Store) GetMaxConcurrentQueries(ctx context.Context, connectionID int64, sourceID *int64) (*int, error) {
	var n *int
	err := s.q.QueryRow(ctx, `
		SELECT max_concurrent FROM guardrails
		 WHERE ($2::bigint IS NULL AND connection_id = $1) OR source_id = $2`, connectionID, sourceID).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return n, err
}

func (s *Store) GuardrailQuota(ctx context.Context, connectionID, sourceID, subjectID int64) (store.GuardrailQuotaRow, error) {
	var out store.GuardrailQuotaRow
	conn, src, err := s.guardrailsPair(ctx, connectionID, sourceID, subjectID)
	if err != nil {
		return store.GuardrailQuotaRow{}, err
	}
	out.Connection, out.Source = conn, src

	var expired int
	for _, c := range []struct {
		stream bool
		into   *store.GuardrailCounts
	}{{false, &out.Counts}, {true, &out.Streams}} {
		if err := s.q.QueryRow(ctx, countLeasesSQL, connectionID, sourceID, subjectID, c.stream).Scan(
			&c.into.ConnectionAll, &c.into.ConnectionUser,
			&c.into.SourceAll, &c.into.SourceUser, &expired); err != nil {
			return store.GuardrailQuotaRow{}, mapErr(err)
		}
	}

	rows, err := s.q.Query(ctx, `
		SELECT connection_id, source_id, subject_id, tat, statement_timestamp()
		  FROM guardrail_rate_state
		 WHERE (connection_id = $1 AND source_id = 0 AND subject_id IN (0, $3))
		    OR (connection_id = 0 AND source_id = $2 AND subject_id IN (0, $3))`,
		connectionID, sourceID, subjectID)
	if err != nil {
		return store.GuardrailQuotaRow{}, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var c, sr, sub int64
		var tat, now time.Time
		if err := rows.Scan(&c, &sr, &sub, &tat, &now); err != nil {
			return store.GuardrailQuotaRow{}, mapErr(err)
		}
		t := tat
		switch {
		case c != 0 && sub == 0:
			out.Tats.ConnectionAll = &t
		case c != 0:
			out.Tats.ConnectionUser = &t
		case sub == 0:
			out.Tats.SourceAll = &t
		default:
			out.Tats.SourceUser = &t
		}
	}
	if err := rows.Err(); err != nil {
		return store.GuardrailQuotaRow{}, mapErr(err)
	}
	if err := s.q.QueryRow(ctx, `SELECT statement_timestamp()`).Scan(&out.Now); err != nil {
		return store.GuardrailQuotaRow{}, mapErr(err)
	}
	return out, nil
}

const guardrailUsageSQL = `
	WITH live AS (
		SELECT *, operation = 'tail' AS stream FROM guardrail_leases WHERE expires_at > statement_timestamp()
	),
	usage AS (
		SELECT 'connection' AS level, l.connection_id AS entity_id,
		       CASE WHEN l.stream THEN 'streams' ELSE 'concurrent' END AS counter, 0::bigint AS subject_id,
		       count(*)::int AS used, x.lim AS lim, NULL::bigint AS period_ms,
		       min(l.started_at) AS oldest_at, NULL::timestamptz AS reset_at,
		       array_remove(array_agg(DISTINCT l.token_slug), NULL) AS token_slugs,
		       FALSE AS has_override
		  FROM live l JOIN guardrails q ON q.connection_id = l.connection_id
		  CROSS JOIN LATERAL (
		       SELECT CASE WHEN l.stream THEN q.max_streams ELSE q.max_concurrent END AS lim
		  ) x
		 WHERE x.lim IS NOT NULL
		 GROUP BY l.connection_id, l.stream, x.lim
		UNION ALL
		SELECT 'connection', l.connection_id,
		       CASE WHEN l.stream THEN 'streams_per_user' ELSE 'concurrent_per_user' END, l.subject_id,
		       count(*)::int, x.lim, NULL,
		       min(l.started_at), NULL,
		       array_remove(array_agg(DISTINCT l.token_slug), NULL),
		       x.has_override
		  FROM live l JOIN guardrails q ON q.connection_id = l.connection_id
		  LEFT JOIN guardrail_overrides o ON o.connection_id = l.connection_id AND o.subject_id = l.subject_id
		  CROSS JOIN LATERAL (
		       SELECT NULLIF(CASE WHEN l.stream THEN coalesce(o.max_streams_per_user, q.max_streams_per_user)
		                          ELSE coalesce(o.max_concurrent_per_user, q.max_concurrent_per_user) END, 0) AS lim,
		              o.subject_id IS NOT NULL AS has_override
		  ) x
		 WHERE x.lim IS NOT NULL
		 GROUP BY l.connection_id, l.subject_id, l.stream, x.lim, x.has_override
		UNION ALL
		SELECT 'source', l.source_id,
		       CASE WHEN l.stream THEN 'streams' ELSE 'concurrent' END, 0,
		       count(*)::int, x.lim, NULL,
		       min(l.started_at), NULL,
		       array_remove(array_agg(DISTINCT l.token_slug), NULL),
		       FALSE
		  FROM live l JOIN guardrails q ON q.source_id = l.source_id
		  CROSS JOIN LATERAL (
		       SELECT CASE WHEN l.stream THEN q.max_streams ELSE q.max_concurrent END AS lim
		  ) x
		 WHERE x.lim IS NOT NULL
		 GROUP BY l.source_id, l.stream, x.lim
		UNION ALL
		SELECT 'source', l.source_id,
		       CASE WHEN l.stream THEN 'streams_per_user' ELSE 'concurrent_per_user' END, l.subject_id,
		       count(*)::int, x.lim, NULL,
		       min(l.started_at), NULL,
		       array_remove(array_agg(DISTINCT l.token_slug), NULL),
		       x.has_override
		  FROM live l JOIN guardrails q ON q.source_id = l.source_id
		  LEFT JOIN guardrail_overrides o ON o.source_id = l.source_id AND o.subject_id = l.subject_id
		  CROSS JOIN LATERAL (
		       SELECT NULLIF(CASE WHEN l.stream THEN coalesce(o.max_streams_per_user, q.max_streams_per_user)
		                          ELSE coalesce(o.max_concurrent_per_user, q.max_concurrent_per_user) END, 0) AS lim,
		              o.subject_id IS NOT NULL AS has_override
		  ) x
		 WHERE x.lim IS NOT NULL
		 GROUP BY l.source_id, l.subject_id, l.stream, x.lim, x.has_override
		UNION ALL
		SELECT CASE WHEN r.source_id = 0 THEN 'connection' ELSE 'source' END,
		       CASE WHEN r.source_id = 0 THEN r.connection_id ELSE r.source_id END,
		       CASE WHEN r.subject_id = 0 THEN 'rate' ELSE 'rate_per_user' END,
		       r.subject_id,
		       least(ceil(extract(epoch FROM r.tat - statement_timestamp()) * 1000 * x.requests / x.period_ms), x.requests)::int,
		       x.requests, x.period_ms,
		       NULL, r.tat,
		       '{}'::text[],
		       o.subject_id IS NOT NULL
		  FROM guardrail_rate_state r
		  JOIN guardrails q
		    ON (r.source_id = 0 AND q.connection_id = r.connection_id)
		    OR (r.source_id <> 0 AND q.source_id = r.source_id)
		  LEFT JOIN guardrail_overrides o
		    ON r.subject_id <> 0 AND o.subject_id = r.subject_id
		   AND ((r.source_id = 0 AND o.connection_id = r.connection_id)
		     OR (r.source_id <> 0 AND o.source_id = r.source_id))
		  CROSS JOIN LATERAL (
		       SELECT CASE WHEN r.subject_id = 0 THEN q.rate_requests
		                   ELSE NULLIF(coalesce(o.rate_per_user_requests, q.rate_per_user_requests), 0) END AS requests,
		              CASE WHEN r.subject_id = 0 THEN q.rate_period_ms
		                   ELSE NULLIF(coalesce(o.rate_per_user_period_ms, q.rate_per_user_period_ms), 0) END AS period_ms
		  ) x
		 WHERE r.tat > statement_timestamp() AND x.requests IS NOT NULL
	),
	named AS (
		SELECT u.level, coalesce(c.slug, s.slug) AS slug, u.counter, usr.username AS subject, usr.kind AS subject_kind,
		       u.token_slugs, u.used, u.lim, u.period_ms, u.oldest_at, u.reset_at, u.has_override
		  FROM usage u
		  LEFT JOIN connections c ON u.level = 'connection' AND c.id = u.entity_id
		  LEFT JOIN sources s ON u.level = 'source' AND s.id = u.entity_id
		  LEFT JOIN users usr ON u.subject_id <> 0 AND usr.id = u.subject_id
	)
	SELECT * FROM named`

func (s *Store) ListGuardrailUsagePage(ctx context.Context, in store.GuardrailUsageListParams) ([]store.GuardrailUsageRow, int, error) {
	var args sqlArgs
	clauses := []string{"slug IS NOT NULL"}
	if in.Level != "" {
		clauses = append(clauses, "level = "+args.add(string(in.Level)))
	}
	if in.Slug != "" {
		clauses = append(clauses, "slug = "+args.add(in.Slug))
	}
	if in.Subject != "" {
		clauses = append(clauses, "subject = "+args.add(in.Subject))
	}
	if c := searchClause(&args, in.Search, "slug", "subject"); c != "" {
		clauses = append(clauses, c)
	}
	clauses = append(clauses, filterClause(in.Where))
	where := whereSQL(clauses...)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM (`+guardrailUsageSQL+`) n`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.GuardrailUsageRow{}, 0, nil
	}
	query := `SELECT * FROM (` + guardrailUsageSQL + `) n` + where +
		` ORDER BY ` + leadingOrder(in.OrderColumn, in.Desc) + `used::float8 / lim DESC, slug ASC, counter ASC, subject ASC NULLS FIRST` +
		windowSQL(&args, in.Window)
	rows := []store.GuardrailUsageRow{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

var guardrailsListSQL = `
	SELECT CASE WHEN q.connection_id IS NOT NULL THEN 'connection' ELSE 'source' END AS level,
	       coalesce(c.slug, s.slug) AS slug, coalesce(c.name, s.name) AS name,
	       q.connection_id, q.source_id, q.max_concurrent, q.max_concurrent_per_user,
	       q.rate_requests, q.rate_period_ms, q.rate_per_user_requests, q.rate_per_user_period_ms,
	       q.timeout_ms, q.max_time_range_ms, q.mcp_logs_max_rows, q.mcp_logs_max_bytes,
	       q.max_streams, q.max_streams_per_user, q.max_stream_bytes_per_minute, q.max_stream_targets,
	       q.updated_at, q.managed_by, ` + etagColumn("q") + `
	  FROM guardrails q
	  LEFT JOIN connections c ON c.id = q.connection_id
	  LEFT JOIN sources s ON s.id = q.source_id`

func (s *Store) ListGuardrailsPage(ctx context.Context, in store.GuardrailsListParams) ([]store.GuardrailsRow, int, error) {
	var args sqlArgs
	var clauses []string
	if in.Level != "" {
		clauses = append(clauses, "level = "+args.add(string(in.Level)))
	}
	if c := searchClause(&args, in.Search, "slug", "name"); c != "" {
		clauses = append(clauses, c)
	}
	clauses = append(clauses, filterClause(in.Where))
	where := whereSQL(clauses...)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM (`+guardrailsListSQL+`) l`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.GuardrailsRow{}, 0, nil
	}
	query := `SELECT * FROM (` + guardrailsListSQL + `) l` + where +
		` ORDER BY ` + leadingOrder(in.OrderColumn, in.Desc) + `level ASC, slug ASC` + windowSQL(&args, in.Window)
	rows := []store.GuardrailsRow{}
	if err := pgxscan.Select(ctx, s.q, &rows, query, args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) LockGuardrails(ctx context.Context, owner store.GuardrailsOwner) error {
	col, id, err := ownerClause(owner)
	if err != nil {
		return err
	}
	var one int
	return mapErr(s.q.QueryRow(ctx, `SELECT 1 FROM guardrails WHERE `+col+` = $1 FOR UPDATE`, id).Scan(&one))
}
