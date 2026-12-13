package postgres

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/store"
)

func (s *Store) BindOIDCIssuer(ctx context.Context, slug, issuer string) (string, bool, error) {
	tag, err := s.q.Exec(ctx,
		`INSERT INTO oidc_issuers (slug, issuer) VALUES ($1, $2) ON CONFLICT (slug) DO NOTHING`,
		slug, issuer)
	if err != nil {
		return "", false, mapErr(err)
	}
	if tag.RowsAffected() == 1 {
		return issuer, true, nil
	}
	var bound string
	if err := s.q.QueryRow(ctx,
		`SELECT issuer FROM oidc_issuers WHERE slug = $1`, slug).Scan(&bound); err != nil {
		return "", false, mapErr(err)
	}
	return bound, false, nil
}

func (s *Store) ReplaceOIDCIssuer(ctx context.Context, slug, issuer string) (string, error) {
	var old string
	err := s.q.QueryRow(ctx,
		`SELECT issuer FROM oidc_issuers WHERE slug = $1 FOR UPDATE`, slug).Scan(&old)
	if err = mapErr(err); err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if _, err := s.q.Exec(ctx, `
		INSERT INTO oidc_issuers (slug, issuer) VALUES ($1, $2)
		ON CONFLICT (slug) DO UPDATE SET issuer = EXCLUDED.issuer, bound_at = now()
	`, slug, issuer); err != nil {
		return "", mapErr(err)
	}
	return old, nil
}
