package users

import (
	"context"

	"github.com/iamtelescope/telescope/internal/domain/apitokens"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func memberOf(u store.User) *audit.Subject {
	return &audit.Subject{Kind: audit.TargetUser, ID: u.ID, Name: u.Username}
}

func CreateBySystem(ctx context.Context, s audit.TxStore, rec *audit.Recorder, in store.CreateUserParams, admin bool, reason string) (store.User, error) {
	var created store.User
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		u, err := tx.CreateUser(ctx, in)
		if err != nil {
			return err
		}
		details := map[string]any{}
		if in.InviteExpiresAt != nil {
			details["invite_expires_at"] = *in.InviteExpiresAt
		}
		if err := rec.Change(ctx, tx, audit.Event{
			Action: audit.UserCreate, Reason: reason, Actor: audit.SystemActor(), Target: userTarget(u), Details: details,
		}, nil, projectUser(u)); err != nil {
			return err
		}
		if admin {
			if err := rolebinding.JoinWithGlobalRole(ctx, rec, tx, audit.SystemActor(), memberOf(u),
				rbac.AdminGroupSlug, rbac.RoleGlobalAdmin, reason); err != nil {
				return err
			}
		}
		created = u
		return nil
	})
	return created, err
}

func SetPasswordBySystem(ctx context.Context, s audit.TxStore, rec *audit.Recorder, u store.User, hash string, revokeTokens bool, reason string) error {
	return audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockUser(ctx, u.ID); err != nil {
			return err
		}
		actor, target := audit.SystemActor(), userTarget(u)
		sessions, err := tx.CountUserSessions(ctx, u.ID)
		if err != nil {
			return err
		}
		var tokens []store.APIToken
		if revokeTokens {
			if tokens, err = tx.GetAPITokensForUpdate(ctx, u.ID, nil); err != nil {
				return err
			}
		}
		if err := tx.SetUserPassword(ctx, u.ID, hash); err != nil {
			return err
		}
		if _, err := rec.Record(ctx, tx, audit.Event{Action: audit.UserPasswordSet, Reason: reason, Actor: actor, Target: target}); err != nil {
			return err
		}
		if sessions > 0 {
			if _, err := rec.Record(ctx, tx, audit.Event{
				Action: audit.UserSessionsRevoke, Reason: reason, Actor: actor, Target: target,
				Details: map[string]any{"sessions": sessions},
			}); err != nil {
				return err
			}
		}
		if !revokeTokens {
			return nil
		}
		owner := model.Principal{ID: u.ID, Username: u.Username, Kind: u.Kind}
		if err := apitokens.RecordRevoked(ctx, rec, tx, actor, owner, tokens, reason); err != nil {
			return err
		}
		return tx.DeleteAllAPITokensByUser(ctx, u.ID)
	})
}

func DeactivateBySystem(ctx context.Context, s audit.TxStore, rec *audit.Recorder, u store.User, reason string) (bool, error) {
	changed := false
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockUser(ctx, u.ID); err != nil {
			return err
		}
		current, err := tx.GetUserByID(ctx, u.ID)
		if err != nil {
			return err
		}
		if !current.IsActive {
			return nil
		}
		if err := tx.SetUserActive(ctx, u.ID, false); err != nil {
			return err
		}
		changed = true
		_, err = rec.Record(ctx, tx, audit.Event{
			Action: audit.UserDeactivate, Reason: reason, Actor: audit.SystemActor(), Target: userTarget(current),
		})
		return err
	})
	return changed, err
}

func GrantAdminBySystem(ctx context.Context, s audit.TxStore, rec *audit.Recorder, u store.User, reason string) error {
	return audit.InTx(ctx, s, func(tx store.Store) error {
		return rolebinding.JoinWithGlobalRole(ctx, rec, tx, audit.SystemActor(), memberOf(u),
			rbac.AdminGroupSlug, rbac.RoleGlobalAdmin, reason)
	})
}
