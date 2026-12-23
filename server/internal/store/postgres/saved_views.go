package postgres

import (
	"context"
	"fmt"

	"github.com/georgysavva/scany/v2/pgxscan"

	"github.com/iamtelescope/telescope/internal/store"
)

// The object half of the advisory key is the user id; this is the class half,
// so the lock cannot collide with another feature's.
const savedViewAdvisoryLockClass int32 = 0x73_76_77_73

const savedViewColumns = `id, uid, slug, name, description, source_id, user_id, scope, shared,
	data, created_at, updated_at, updated_by_id, version, managed_by`

var savedViewVolatile = []string{"updated_by_id", "version"}

var savedViewSelect = savedViewColumns + ", " + etagColumn("saved_views", savedViewVolatile...)

// Mirrors the domain's visibility rule, which still applies it again on the
// way out. Applying it here as well is about what crosses the wire: a listing
// used to fetch every view of the source -- every other user's private one, in
// full, data and all -- and then drop the ones the caller could not see. One
// person's views made another person's listing heavier, and records saved
// before the size cap are still out there.
func savedViewVisibleTo(userParam string) string {
	return `(scope = 'source' OR (scope = 'personal' AND (user_id = ` + userParam + ` OR shared)))`
}

func (s *Store) ListVisibleSavedViewsPage(ctx context.Context, in store.SavedViewListParams) ([]store.SavedView, int, error) {
	var args sqlArgs
	source := args.add(in.SourceID)
	user := args.add(in.UserID)
	where := whereSQL(
		"source_id = "+source,
		savedViewVisibleTo(user),
		searchClause(&args, in.Search, "name", "description", "data->>'columns'", "data->>'query'"),
		filterClause(in.Where),
	)

	var total int
	if err := s.q.QueryRow(ctx, `SELECT count(*) FROM saved_views v`+where, args...).Scan(&total); err != nil {
		return nil, 0, mapErr(err)
	}
	if total == 0 {
		return []store.SavedView{}, 0, nil
	}

	order := " ORDER BY " + leadingOrder(in.OrderColumn, in.Desc) + "CASE WHEN scope = 'source' THEN 1 WHEN user_id = " + user + " THEN 0 ELSE 2 END ASC, "
	if rank := searchRank(&args, in.Search, "name"); rank != "" {
		order += rank + " ASC, "
	}
	order += "lower(name) ASC, id ASC"

	rows := []store.SavedView{}
	if err := pgxscan.Select(ctx, s.q, &rows,
		`SELECT `+savedViewColumns+`, `+etagColumn("v", savedViewVolatile...)+` FROM saved_views v`+where+order+windowSQL(&args, in.Window),
		args...); err != nil {
		return nil, 0, mapErr(err)
	}
	return rows, total, nil
}

func (s *Store) GetVisibleSavedViewBySlug(ctx context.Context, sourceID, userID int64, slug string) (store.SavedView, error) {
	var v store.SavedView
	if err := pgxscan.Get(ctx, s.q, &v, `
		SELECT `+savedViewSelect+`
		FROM saved_views
		WHERE source_id = $1 AND slug = $3 AND `+savedViewVisibleTo("$2"),
		sourceID, userID, slug); err != nil {
		return store.SavedView{}, mapErr(err)
	}
	return v, nil
}

func (s *Store) GetSavedViewForUpdate(ctx context.Context, id int64) (store.SavedView, error) {
	var v store.SavedView
	err := pgxscan.Get(ctx, s.q, &v,
		`SELECT `+savedViewSelect+` FROM saved_views WHERE id = $1 FOR UPDATE`, id)
	if err != nil {
		return store.SavedView{}, mapErr(err)
	}
	return v, nil
}

func (s *Store) GetSavedView(ctx context.Context, id int64) (store.SavedView, error) {
	var v store.SavedView
	err := pgxscan.Get(ctx, s.q, &v,
		`SELECT `+savedViewSelect+` FROM saved_views WHERE id = $1`, id)
	if err != nil {
		return store.SavedView{}, mapErr(err)
	}
	return v, nil
}

// Everything this user has saved, anywhere. The limit used to be counted per
// source and only over personal views, which made it a limit of N per source
// rather than N per user, and let a source-scoped view be converted to a
// personal one after the allowance was already spent.
func (s *Store) CountSavedViewsByUser(ctx context.Context, userID int64) (int, error) {
	var n int
	err := s.q.QueryRow(ctx, `
		SELECT count(*)::int FROM saved_views WHERE user_id = $1
	`, userID).Scan(&n)
	if err != nil {
		return 0, mapErr(err)
	}
	return n, nil
}

func (s *Store) ListSavedViewQueries(ctx context.Context, sourceID int64) ([]string, error) {
	queries := []string{}
	if err := pgxscan.Select(ctx, s.q, &queries, `
		SELECT data->>'query' FROM saved_views
		WHERE source_id = $1 AND coalesce(data->>'query', '') <> ''
	`, sourceID); err != nil {
		return nil, mapErr(err)
	}
	return queries, nil
}

// Counting and then inserting in two separate statements let concurrent
// creates pass the same check, so the limit is held across the pair: the lock
// is taken on the user, not the table, so two people saving a view at once
// still do not wait on each other.
func (s *Store) CreateSavedViewWithinLimit(ctx context.Context, in store.CreateSavedViewParams, maxPerUser int) (store.SavedView, error) {
	if maxPerUser <= 0 || in.UserID == nil {
		return s.CreateSavedView(ctx, in)
	}

	var out store.SavedView
	err := s.WithTx(ctx, func(tx store.Store) error {
		ps := tx.(*Store)
		if _, err := ps.q.Exec(ctx, "SELECT pg_advisory_xact_lock($1, $2)",
			savedViewAdvisoryLockClass, int32(*in.UserID)); err != nil {
			return fmt.Errorf("postgres: saved view advisory lock: %w", err)
		}

		n, err := tx.CountSavedViewsByUser(ctx, *in.UserID)
		if err != nil {
			return err
		}
		if n >= maxPerUser {
			return store.ErrSavedViewLimitReached
		}
		created, err := tx.CreateSavedView(ctx, in)
		if err != nil {
			return err
		}
		out = created
		return nil
	})
	if err != nil {
		return store.SavedView{}, err
	}
	return out, nil
}

func (s *Store) CreateSavedView(ctx context.Context, in store.CreateSavedViewParams) (store.SavedView, error) {
	var out store.SavedView
	err := pgxscan.Get(ctx, s.q, &out, `
		INSERT INTO saved_views (
			slug, name, description, source_id, user_id, scope, shared,
			data, updated_by_id, managed_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9, $10)
		RETURNING `+savedViewSelect,
		in.Slug, in.Name, in.Description, in.SourceID, in.UserID,
		in.Scope, in.Shared, string(in.Data), in.UpdatedByID, in.ManagedBy)
	if err != nil {
		return store.SavedView{}, mapErr(err)
	}
	return out, nil
}

func (s *Store) UpdateSavedView(ctx context.Context, in store.UpdateSavedViewParams) error {
	tag, err := s.q.Exec(ctx, `
		UPDATE saved_views SET
			name = $2, description = $3, scope = $4,
			shared = $5, data = $6::jsonb, updated_at = now(),
			updated_by_id = $7, version = version + 1, managed_by = $8
		WHERE id = $1
	`, in.ID, in.Name, in.Description, in.Scope,
		in.Shared, string(in.Data), in.UpdatedByID, in.ManagedBy)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (s *Store) DeleteSavedView(ctx context.Context, id int64) error {
	tag, err := s.q.Exec(ctx, `DELETE FROM saved_views WHERE id = $1`, id)
	if err != nil {
		return mapErr(err)
	}
	if tag.RowsAffected() == 0 {
		return store.ErrNotFound
	}
	return nil
}
