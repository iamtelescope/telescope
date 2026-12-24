package postgres

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/georgysavva/scany/v2/pgxscan"
	"github.com/jackc/pgx/v5"

	"github.com/iamtelescope/telescope/internal/store"
)

const auditColumns = `id, time, action, category, outcome, reason,
	actor_kind, actor_id, actor_name, token_id, token_slug, token_prefix,
	via, host(ip) AS ip, user_agent, request_id,
	target_kind, target_id, target_slug, subject_kind, subject_id, subject_name,
	changes, details`

func jsonOrEmpty(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte("{}")
	}
	return raw
}

const insertAuditEventSQL = `
	INSERT INTO audit_events (
		action, category, outcome, reason,
		actor_kind, actor_id, actor_name, token_id, token_slug, token_prefix,
		via, ip, user_agent, request_id,
		target_kind, target_id, target_slug, subject_kind, subject_id, subject_name,
		changes, details)
	VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::inet, $13, $14,
		$15, $16, $17, $18, $19, $20, $21, $22)
	RETURNING ` + auditColumns

func auditEventArgs(e store.AuditEvent) []any {
	return []any{
		e.Action, e.Category, e.Outcome, e.Reason,
		e.ActorKind, e.ActorID, e.ActorName, e.TokenID, e.TokenSlug, e.TokenPrefix,
		e.Via, e.IP, e.UserAgent, e.RequestID,
		e.TargetKind, e.TargetID, e.TargetSlug, e.SubjectKind, e.SubjectID, e.SubjectName,
		jsonOrEmpty(e.Changes), jsonOrEmpty(e.Details),
	}
}

func (s *Store) InsertAuditEvent(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	var out store.AuditEvent
	if err := pgxscan.Get(ctx, s.q, &out, insertAuditEventSQL, auditEventArgs(e)...); err != nil {
		return store.AuditEvent{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) InsertAuditEvents(ctx context.Context, events []store.AuditEvent) ([]store.AuditEvent, error) {
	if len(events) == 0 {
		return nil, nil
	}
	b := &pgx.Batch{}
	for _, e := range events {
		b.Queue(insertAuditEventSQL, auditEventArgs(e)...)
	}
	br := s.q.SendBatch(ctx, b)
	out := make([]store.AuditEvent, len(events))
	for i := range events {
		rows, err := br.Query()
		if err == nil {
			err = pgxscan.ScanOne(&out[i], rows)
		}
		if err != nil {
			_ = br.Close()
			return nil, mapErr(err)
		}
	}
	return out, mapErr(br.Close())
}

func (s *Store) InsertAuditDeletion(ctx context.Context, target store.AuditTarget) error {
	_, err := s.q.Exec(ctx, `
		INSERT INTO audit_deletions (target_kind, target_id) VALUES ($1, $2)
		ON CONFLICT (target_kind, target_id) DO NOTHING`, target.Kind, target.ID)
	return mapErr(err)
}

func auditClauses(in store.AuditListParams, args *sqlArgs) []string {
	clauses := []string{
		"time >= " + args.add(in.From),
		"time < " + args.add(in.To),
	}
	if in.Target != nil {
		clauses = append(clauses, "target_kind = "+args.add(in.Target.Kind)+" AND target_id = "+args.add(in.Target.ID))
	}
	if in.TargetOrSubject != nil {
		kind, id := args.add(in.TargetOrSubject.Kind), args.add(in.TargetOrSubject.ID)
		clauses = append(clauses, "((target_kind = "+kind+" AND target_id = "+id+") OR (subject_kind = "+kind+" AND subject_id = "+id+"))")
	}
	if in.Cursor != nil {
		op := ">"
		if in.Desc {
			op = "<"
		}
		clauses = append(clauses, "(time, id) "+op+" ("+args.add(in.Cursor.Time)+", "+args.add(in.Cursor.ID)+")")
	}
	if in.Where != "" {
		clauses = append(clauses, "("+in.Where+")")
	}
	return clauses
}

func (s *Store) boundedRead(ctx context.Context, read func(ps *Store) error) error {
	return mapErr(s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if _, err := ps.q.Exec(ctx, `SET LOCAL statement_timeout = `+strconv.Itoa(int(auditReadTimeout.Milliseconds()))); err != nil {
			return err
		}
		return read(ps)
	}))
}

func (s *Store) ListAuditEventsPage(ctx context.Context, in store.AuditListParams) ([]store.AuditEvent, error) {
	var args sqlArgs
	clauses := auditClauses(in, &args)
	order := " ORDER BY time ASC, id ASC"
	if in.Desc {
		order = " ORDER BY time DESC, id DESC"
	}
	if in.OrderColumn != "" {
		dir := " ASC"
		if in.OrderDesc {
			dir = " DESC"
		}
		order = " ORDER BY " + in.OrderColumn + dir + ", time DESC, id DESC"
	}
	page := ` LIMIT ` + args.add(in.Limit)
	if in.Offset > 0 {
		page += ` OFFSET ` + args.add(in.Offset)
	}
	rows := []store.AuditEvent{}
	err := s.boundedRead(ctx, func(ps *Store) error {
		return pgxscan.Select(ctx, ps.q, &rows, `SELECT `+auditColumns+` FROM audit_events`+whereSQL(clauses...)+order+page, args...)
	})
	if err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *Store) CountAuditEvents(ctx context.Context, in store.AuditListParams) (int, error) {
	in.Cursor = nil
	var args sqlArgs
	clauses := auditClauses(in, &args)
	var n int
	err := s.boundedRead(ctx, func(ps *Store) error {
		return ps.q.QueryRow(ctx, `SELECT count(*) FROM audit_events`+whereSQL(clauses...), args...).Scan(&n)
	})
	return n, err
}

func (s *Store) ListAuditObjectNames(ctx context.Context, kind string, ids []int64) (map[int64]string, error) {
	out := make(map[int64]string, len(ids))
	query := ""
	switch kind {
	case "source":
		query = `SELECT id, slug FROM sources WHERE id = ANY($1)`
	case "connection":
		query = `SELECT id, slug FROM connections WHERE id = ANY($1)`
	case "group":
		query = `SELECT id, slug FROM groups WHERE id = ANY($1)`
	case "role":
		query = `SELECT id, slug FROM roles WHERE id = ANY($1)`
	case store.UserKindUser:
		query = `SELECT id, username FROM users WHERE kind = 'user' AND id = ANY($1)`
	case store.UserKindServiceAccount:
		query = `SELECT id, username FROM users WHERE kind = 'service_account' AND id = ANY($1)`
	}
	if query == "" || len(ids) == 0 {
		return out, nil
	}
	rows, err := s.q.Query(ctx, query, ids)
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, mapErr(err)
		}
		out[id] = name
	}
	return out, mapErr(rows.Err())
}

const auditReadTimeout = 15 * time.Second

func (s *Store) ListTokenScopeHolders(ctx context.Context, kind string, id int64) ([]store.TokenScopeHolder, error) {
	col := ""
	switch kind {
	case "source":
		col = "sc.source_id"
	case "connection":
		col = "sc.connection_id"
	case "service_account":
		col = "sc.service_account_id"
	default:
		return nil, nil
	}
	rows := []store.TokenScopeHolder{}
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT t.id AS token_id, t.slug AS token_slug, u.id AS owner_id, u.username AS owner_name,
		       u.kind AS owner_kind, sc.permissions
		  FROM api_token_scopes sc
		  JOIN api_tokens t ON t.id = sc.token_id
		  JOIN users u ON u.id = t.user_id
		 WHERE `+col+` = $1
		 ORDER BY t.id`, id)
	return rows, mapErr(err)
}

func (s *Store) ListPersonalViewsBySource(ctx context.Context, sourceID int64) ([]store.PersonalViewRef, error) {
	rows := []store.PersonalViewRef{}
	err := pgxscan.Select(ctx, s.q, &rows, `
		SELECT v.id, v.slug, v.name, u.id AS owner_id, u.username AS owner_name
		  FROM saved_views v
		  JOIN users u ON u.id = v.user_id
		 WHERE v.source_id = $1 AND v.scope = 'personal'
		 ORDER BY v.id`, sourceID)
	return rows, mapErr(err)
}
