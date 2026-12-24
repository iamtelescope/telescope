package rolebinding

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

func SetManager(ctx context.Context, rec *audit.Recorder, s audit.TxStore, t SetTarget, uid, manager string) (Binding, error) {
	return setManager(ctx, rec, s, t, manager, func(tx store.Store) (store.RoleBindingRow, error) {
		return tx.GetRoleBindingByUID(ctx, t.Object, t.ObjectID, uid)
	})
}

func SetManagerOf(ctx context.Context, rec *audit.Recorder, s audit.TxStore, t SetTarget, sub Subject, role, manager string) (Binding, error) {
	return setManager(ctx, rec, s, t, manager, func(tx store.Store) (store.RoleBindingRow, error) {
		key, missing, err := Resolve(ctx, tx, t.ObjectID, sub, role)
		if err != nil {
			return store.RoleBindingRow{}, err
		}
		if missing != "" {
			return store.RoleBindingRow{}, store.ErrNotFound
		}
		return tx.GetRoleBinding(ctx, t.Object, key)
	})
}

func setManager(ctx context.Context, rec *audit.Recorder, s audit.TxStore, t SetTarget, manager string, find func(store.Store) (store.RoleBindingRow, error)) (Binding, error) {
	var row store.RoleBindingRow
	var ev audit.Event
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockRoleBindings(ctx, t.Object, t.ObjectID); err != nil {
			return err
		}
		var err error
		row, err = find(tx)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		m := t.mutation(rowKey(t.ObjectID, row), Subject{Kind: row.SubjectKind, Name: row.SubjectName})
		grant, _ := Actions(t.Object)
		ev = m.event(grant)
		if err := t.Authority.check(ctx, tx, m); err != nil {
			return err
		}
		label, err := managed.Next(ctx, row.ManagedBy, &manager)
		if err != nil || label == row.ManagedBy {
			return err
		}
		if err := tx.SetRoleBindingManagedBy(ctx, t.Object, row.UID, label); err != nil {
			return err
		}
		before := row.ManagedBy
		row.ManagedBy = label
		return rec.Change(ctx, tx, ev, managerAudit{managed.Audit(before)}, managerAudit{managed.Audit(label)})
	})
	if err != nil {
		rec.Refused(ctx, s, err, ev)
		return Binding{}, err
	}
	return FromRow(row), nil
}

type managerAudit struct {
	Manager *string `json:"manager,omitempty"`
}
