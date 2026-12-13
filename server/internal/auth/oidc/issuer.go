package oidc

import (
	"context"
	"fmt"
	"sort"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/store"
)

type IssuerChangedError struct {
	Slug       string
	Bound      string
	Configured string
}

func (e *IssuerChangedError) Error() string {
	return fmt.Sprintf("auth.providers.oidc %q: issuer_url is %q, but the accounts of %s belong to the issuer %q. "+
		"A sub is unique only within one issuer, so the accounts would go to whoever has the same sub at the new issuer. "+
		"For a provider with other people, give the entry a new slug. "+
		"If the new issuer knows the same people under the same sub, run `telescope auth rebind-issuer %s`",
		e.Slug, e.Configured, ProviderName(e.Slug), e.Bound, e.Slug)
}

type issuerRecord struct {
	Issuer string `json:"issuer"`
}

func issuerTarget(slug string) audit.Target {
	return audit.Target{Kind: audit.TargetGlobal, Slug: ProviderName(slug)}
}

func BindIssuers(ctx context.Context, s audit.TxStore, rec *audit.Recorder, issuers map[string]string) error {
	slugs := make([]string, 0, len(issuers))
	for slug := range issuers {
		slugs = append(slugs, slug)
	}
	sort.Strings(slugs)
	for _, slug := range slugs {
		issuer := issuers[slug]
		err := audit.InTx(ctx, s, func(tx store.Store) error {
			bound, inserted, err := tx.BindOIDCIssuer(ctx, slug, issuer)
			if err != nil {
				return err
			}
			if inserted {
				return rec.Change(ctx, tx, audit.Event{
					Action: audit.GlobalOIDCIssuerBind, Reason: "first start with " + ProviderName(slug),
					Actor: audit.SystemActor(), Target: issuerTarget(slug),
				}, nil, issuerRecord{issuer})
			}
			if bound != issuer {
				return &IssuerChangedError{Slug: slug, Bound: bound, Configured: issuer}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func RebindIssuer(ctx context.Context, s audit.TxStore, rec *audit.Recorder, slug, issuer, reason string) (string, error) {
	var old string
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		var err error
		old, err = tx.ReplaceOIDCIssuer(ctx, slug, issuer)
		if err != nil {
			return err
		}
		var before any
		if old != "" {
			before = issuerRecord{old}
		}
		return rec.Change(ctx, tx, audit.Event{
			Action: audit.GlobalOIDCIssuerBind, Reason: reason,
			Actor: audit.SystemActor(), Target: issuerTarget(slug),
		}, before, issuerRecord{issuer})
	})
	return old, err
}
