package rolebinding

import (
	"context"
	"errors"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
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

type CoverageStore interface {
	audit.TxStore
	rbac.GlobalRBACStore
}

func RequireCovers(ctx context.Context, rec *audit.Recorder, s CoverageStore, caller model.Principal, m Mutation, action audit.Action, held []string) error {
	if m.Object != store.RoleBindingObjectGlobal {
		var err error
		if held, err = rbac.ObjectHeldForCoverage(ctx, s, caller, held); err != nil {
			return err
		}
	}
	err := rbac.RequireCoversRole(ctx, s, string(m.Object), m.Slug, held, m.Key.Role)
	var denied *rbac.NotCoveredError
	if errors.As(err, &denied) {
		rec.Refused(ctx, s, err, m.event(action))
	}
	return err
}

var ErrRoleGone = errors.New("rolebinding: the role no longer exists")

func Grant(ctx context.Context, rec *audit.Recorder, tx store.Store, m Mutation) (store.RoleBindingRow, bool, error) {
	if !rbac.IsBuiltinRole(m.Key.Role) {
		if _, err := tx.LockRole(ctx, string(m.Object), m.Key.Role); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.RoleBindingRow{}, false, ErrRoleGone
			}
			return store.RoleBindingRow{}, false, err
		}
	}
	row, created, err := tx.GrantRoleBinding(ctx, m.Object, m.Key)
	if err != nil || !created {
		return row, created, err
	}
	grant, _ := Actions(m.Object)
	_, err = rec.Record(ctx, tx, m.event(grant))
	return row, created, err
}

func Revoke(ctx context.Context, rec *audit.Recorder, tx store.Store, m Mutation) (bool, error) {
	n, err := tx.RevokeRoleBinding(ctx, m.Object, m.Key)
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
