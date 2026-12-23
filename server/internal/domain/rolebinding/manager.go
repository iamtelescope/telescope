package rolebinding

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/store"
)

func SetManager(ctx context.Context, rec *audit.Recorder, s audit.TxStore, t SetTarget, uid, manager string) (Binding, error) {
	var row store.RoleBindingRow
	var ev audit.Event
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		if err := tx.LockRoleBindings(ctx, t.Object, t.ObjectID); err != nil {
			return err
		}
		var err error
		row, err = tx.GetRoleBindingByUID(ctx, t.Object, t.ObjectID, uid)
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
