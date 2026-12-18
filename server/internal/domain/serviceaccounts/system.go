package serviceaccounts

import (
	"context"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/common"
	tokensdomain "github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const SystemTokenName = "cli"

func TokenBySystem(ctx context.Context, s audit.TxStore, rec *audit.Recorder, slug, role, reason string) (tokensdomain.Token, error) {
	if err := common.ValidateSlug(slug); err != nil {
		return tokensdomain.Token{}, err
	}
	var token tokensdomain.Token
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if _, known, err := rbac.ResolveRole(ctx, tx, rbac.RoleKindGlobal, role); err != nil {
			return err
		} else if !known {
			return fmt.Errorf("unknown global role: %q", role)
		}
		sa, err := ensureBySystem(ctx, tx, rec, slug, reason)
		if err != nil {
			return err
		}
		if !sa.IsActive {
			return ErrDisabled
		}
		_, _, err = rolebinding.Grant(ctx, rec, tx, rolebinding.Mutation{
			Object:  store.RoleBindingObjectGlobal,
			Key:     store.RoleBindingKey{Role: role, UserID: &sa.ID},
			Subject: rolebinding.Subject{Kind: string(store.RoleBindingSubjectServiceAccount), Name: sa.Username},
			Actor:   audit.SystemActor(),
			Reason:  reason,
		})
		if err != nil {
			return err
		}
		token, err = tokensdomain.CreateFullBySystem(ctx, rec, tx, accountPrincipal(sa), SystemTokenName, reason)
		return err
	})
	return token, err
}

func ensureBySystem(ctx context.Context, tx store.Store, rec *audit.Recorder, slug, reason string) (store.ServiceAccount, error) {
	sa, err := tx.GetServiceAccountByUsername(ctx, slug)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return sa, err
	}
	sa, err = tx.CreateServiceAccount(ctx, store.CreateServiceAccountParams{
		Username:  slug,
		OwnerRole: rbac.RoleServiceAccountOwner,
	})
	if errors.Is(err, store.ErrUsernameTaken) {
		return store.ServiceAccount{}, ErrSlugTaken
	}
	if err != nil {
		return store.ServiceAccount{}, err
	}
	err = rec.Change(ctx, tx, audit.Event{
		Action: audit.ServiceAccountCreate, Reason: reason, Actor: audit.SystemActor(), Target: accountTarget(sa),
	}, nil, projectAccount(sa))
	return sa, err
}
