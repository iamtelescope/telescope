package rolebinding

import (
	"context"
	"errors"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func AuditSubject(s Subject, key store.RoleBindingKey) *audit.Subject {
	switch store.RoleBindingSubject(s.Kind) {
	case store.RoleBindingSubjectGroup:
		return &audit.Subject{Kind: audit.TargetGroup, ID: *key.GroupID, Name: s.Name}
	case store.RoleBindingSubjectServiceAccount:
		return &audit.Subject{Kind: audit.TargetServiceAccount, ID: *key.UserID, Name: s.Name}
	default:
		return &audit.Subject{Kind: audit.TargetUser, ID: *key.UserID, Name: s.Name}
	}
}

func Actions(object store.RoleBindingObject) (grant, revoke audit.Action) {
	switch object {
	case store.RoleBindingObjectConnection:
		return audit.ConnectionRoleGrant, audit.ConnectionRoleRevoke
	case store.RoleBindingObjectSource:
		return audit.SourceRoleGrant, audit.SourceRoleRevoke
	case store.RoleBindingObjectServiceAccount:
		return audit.ServiceAccountRoleGrant, audit.ServiceAccountRoleRevoke
	default:
		return audit.GlobalRoleGrant, audit.GlobalRoleRevoke
	}
}

func AuditTarget(object store.RoleBindingObject, id int64, slug string) audit.Target {
	switch object {
	case store.RoleBindingObjectConnection:
		return audit.TargetOf(audit.TargetConnection, id, slug)
	case store.RoleBindingObjectSource:
		return audit.TargetOf(audit.TargetSource, id, slug)
	case store.RoleBindingObjectServiceAccount:
		return audit.TargetOf(audit.TargetServiceAccount, id, slug)
	default:
		return audit.Target{Kind: audit.TargetGlobal}
	}
}

type Mutation struct {
	Object  store.RoleBindingObject
	Key     store.RoleBindingKey
	Slug    string
	Subject Subject
	Actor   audit.Actor
	Reason  string
	Options Options
}

func (m Mutation) event(action audit.Action) audit.Event {
	return audit.Event{
		Action:  action,
		Reason:  m.Reason,
		Actor:   m.Actor,
		Target:  AuditTarget(m.Object, m.Key.ObjectID, m.Slug),
		Subject: AuditSubject(m.Subject, m.Key),
		Details: map[string]any{"role": m.Key.Role},
	}
}

var ErrRoleGone = errors.New("rolebinding: the role no longer exists")

var ErrAlreadyHeld = errors.New("rolebinding: the subject already holds the role")

var ErrNotFound = errors.New("rolebinding: role binding not found")

func Grant(ctx context.Context, rec *audit.Recorder, tx store.Store, m Mutation) (store.RoleBindingRow, bool, error) {
	if err := tx.LockRoleBindings(ctx, m.Object, m.Key.ObjectID); err != nil {
		return store.RoleBindingRow{}, false, err
	}
	if !rbac.IsBuiltinRole(m.Key.Role) {
		if _, err := tx.LockRole(ctx, string(m.Object), m.Key.Role); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.RoleBindingRow{}, false, ErrRoleGone
			}
			return store.RoleBindingRow{}, false, err
		}
	}
	row, created, err := tx.GrantRoleBinding(ctx, m.Object, m.Key)
	if err == nil && !created && m.Options.RequireNew {
		return row, false, ErrAlreadyHeld
	}
	if err != nil || !created {
		return row, created, err
	}
	if m.Options.ManagedBy != "" {
		if err := tx.SetRoleBindingManagedBy(ctx, m.Object, row.UID, m.Options.ManagedBy); err != nil {
			return row, created, err
		}
		row.ManagedBy = m.Options.ManagedBy
	}
	grant, _ := Actions(m.Object)
	ev := m.event(grant)
	if row.ManagedBy != "" {
		ev.Details["manager"] = row.ManagedBy
	}
	_, err = rec.Record(ctx, tx, ev)
	return row, created, err
}

func Revoke(ctx context.Context, rec *audit.Recorder, tx store.Store, m Mutation) (bool, error) {
	key := m.Key
	key.UID = strings.ToLower(m.Options.UID)
	if err := tx.LockRoleBindings(ctx, m.Object, m.Key.ObjectID); err != nil {
		return false, err
	}
	current, err := tx.GetRoleBinding(ctx, m.Object, m.Key)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if key.UID != "" && current.UID != key.UID {
		return false, nil
	}
	if err := managed.Check(ctx, current.ManagedBy); err != nil {
		return false, err
	}
	n, err := tx.RevokeRoleBinding(ctx, m.Object, key)
	if err != nil || n == 0 {
		return false, err
	}
	_, revoke := Actions(m.Object)
	_, err = rec.Record(ctx, tx, m.event(revoke))
	return true, err
}

func HeldGone(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, subject *audit.Subject, reason string) error {
	var userID, groupID *int64
	if subject.Kind == audit.TargetGroup {
		groupID = &subject.ID
	} else {
		userID = &subject.ID
	}
	held, err := tx.ListBindingsHeldBy(ctx, userID, groupID)
	if err != nil {
		return err
	}
	for _, h := range held {
		var id int64
		if h.ObjectID != nil {
			id = *h.ObjectID
		}
		_, revoke := Actions(h.Object)
		if _, err := rec.Record(ctx, tx, audit.Event{
			Action:  revoke,
			Reason:  reason,
			Actor:   actor,
			Target:  AuditTarget(h.Object, id, h.ObjectSlug),
			Subject: subject,
			Details: map[string]any{"role": h.Role},
		}); err != nil {
			return err
		}
	}
	return nil
}

func MembershipsGone(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, subject *audit.Subject, reason string) error {
	groups, err := tx.ListGroupsOf(ctx, subject.ID)
	if err != nil {
		return err
	}
	for _, g := range groups {
		if _, err := rec.Record(ctx, tx, audit.Event{
			Action:  audit.GroupMemberRemove,
			Reason:  reason,
			Actor:   actor,
			Target:  audit.TargetOf(audit.TargetGroup, g.ID, g.Slug),
			Subject: subject,
		}); err != nil {
			return err
		}
	}
	return nil
}

func EnsureGroup(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, slug, reason string) (store.Group, error) {
	created, err := tx.EnsureGroup(ctx, slug)
	if err != nil {
		return store.Group{}, err
	}
	g, err := tx.GetGroupBySlug(ctx, slug)
	if err != nil || !created {
		return g, err
	}
	err = rec.Change(ctx, tx, audit.Event{
		Action: audit.GroupCreate, Reason: reason, Actor: actor, Target: audit.TargetOf(audit.TargetGroup, g.ID, g.Slug),
	}, nil, map[string]any{"slug": g.Slug, "name": g.Name})
	return g, err
}

func JoinGroup(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, member *audit.Subject, g store.Group, reason string) error {
	groups, err := tx.ListGroupsOf(ctx, member.ID)
	if err != nil {
		return err
	}
	for _, have := range groups {
		if have.ID == g.ID {
			return nil
		}
	}
	if err := tx.AddUsersToGroup(ctx, g.ID, []int64{member.ID}); err != nil {
		return err
	}
	_, err = rec.Record(ctx, tx, audit.Event{
		Action: audit.GroupMemberAdd, Reason: reason, Actor: actor,
		Target: audit.TargetOf(audit.TargetGroup, g.ID, g.Slug), Subject: member,
	})
	return err
}

func JoinWithGlobalRole(ctx context.Context, rec *audit.Recorder, tx store.Store, actor audit.Actor, member *audit.Subject, slug, role, reason string) error {
	if err := tx.LockServiceAccountGraph(ctx); err != nil {
		return err
	}
	g, err := EnsureGroup(ctx, rec, tx, actor, slug, reason)
	if err != nil {
		return err
	}
	if _, _, err := Grant(ctx, rec, tx, Mutation{
		Object:  store.RoleBindingObjectGlobal,
		Key:     store.RoleBindingKey{GroupID: &g.ID, Role: role},
		Subject: Subject{Kind: string(store.RoleBindingSubjectGroup), Name: g.Slug},
		Actor:   actor,
		Reason:  reason,
	}); err != nil {
		return err
	}
	return JoinGroup(ctx, rec, tx, actor, member, g, reason)
}
