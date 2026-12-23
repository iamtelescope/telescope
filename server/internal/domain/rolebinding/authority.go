package rolebinding

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type Authority struct {
	Caller model.Principal
	Held   func(ctx context.Context, tx store.Store) ([]string, error)
}

func (a Authority) heldFor(ctx context.Context, tx store.Store, object store.RoleBindingObject) ([]string, error) {
	held, err := a.Held(ctx, tx)
	if err != nil || object == store.RoleBindingObjectGlobal {
		return held, err
	}
	return rbac.ObjectHeldForCoverage(ctx, tx, a.Caller, held)
}

func lockCustomRole(ctx context.Context, tx store.Store, object store.RoleBindingObject, role string) error {
	if rbac.IsBuiltinRole(role) {
		return nil
	}
	_, err := tx.LockRole(ctx, string(object), role)
	if errors.Is(err, store.ErrNotFound) {
		return ErrRoleGone
	}
	return err
}

func (a Authority) check(ctx context.Context, tx store.Store, m Mutation) error {
	ctx = rbac.WithRoleBook(ctx)
	held, err := a.heldFor(ctx, tx, m.Object)
	if err != nil {
		return err
	}
	return rbac.RequireCoversRole(ctx, tx, string(m.Object), m.Slug, held, m.Key.Role)
}

func GrantAs(ctx context.Context, rec *audit.Recorder, s audit.TxStore, a Authority, m Mutation) (store.RoleBindingRow, bool, error) {
	var row store.RoleBindingRow
	var created bool
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockRoleBindings(ctx, m.Object, m.Key.ObjectID); err != nil {
			return err
		}
		if err := lockCustomRole(ctx, tx, m.Object, m.Key.Role); err != nil {
			return err
		}
		if err := a.check(ctx, tx, m); err != nil {
			return err
		}
		var err error
		row, created, err = Grant(ctx, rec, tx, m)
		return err
	})
	if err != nil {
		grant, _ := Actions(m.Object)
		rec.Refused(ctx, s, err, m.event(grant))
		return store.RoleBindingRow{}, false, err
	}
	return row, created, nil
}

func RevokeAs(ctx context.Context, rec *audit.Recorder, s audit.TxStore, a Authority, m Mutation) (bool, error) {
	var removed bool
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockRoleBindings(ctx, m.Object, m.Key.ObjectID); err != nil {
			return err
		}
		if err := a.check(ctx, tx, m); err != nil {
			return err
		}
		var err error
		removed, err = Revoke(ctx, rec, tx, m)
		return err
	})
	if err != nil {
		_, revoke := Actions(m.Object)
		rec.Refused(ctx, s, err, m.event(revoke))
		return false, err
	}
	return removed, nil
}
