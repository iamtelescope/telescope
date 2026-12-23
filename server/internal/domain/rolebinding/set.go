package rolebinding

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const MaxSetEntries = 10000

var ErrRevisionMismatch = errors.New("rolebinding: the list changed after it was read")

type LosesAccessError struct {
	What string
}

func (e *LosesAccessError) Error() string {
	return fmt.Sprintf("after this change you could no longer change the %s", e.What)
}

type Entry struct {
	Subject Subject
	Role    string
}

type SetInput struct {
	Entries  []Entry
	Revision string
}

type SetResult struct {
	Bindings []Binding
	Granted  []Binding
	Revoked  []Binding
	Revision string
}

type SetTarget struct {
	Object    store.RoleBindingObject
	ObjectID  int64
	Slug      string
	Authority Authority
	What      string
}

func EntryField(i int, key string) string {
	return fmt.Sprintf("role_bindings[%d].%s", i, key)
}

func resolveSubjects(ctx context.Context, tx store.Store, entries []Entry) (map[Subject]store.RoleBindingKey, error) {
	var names, slugs []string
	for _, e := range entries {
		if e.Subject.Kind == string(store.RoleBindingSubjectGroup) {
			slugs = append(slugs, e.Subject.Name)
		} else {
			names = append(names, e.Subject.Name)
		}
	}
	users, err := tx.GetUserRefsByUsernames(ctx, names)
	if err != nil {
		return nil, err
	}
	groups, err := tx.GetGroupIDsBySlugs(ctx, slugs)
	if err != nil {
		return nil, err
	}
	out := make(map[Subject]store.RoleBindingKey, len(entries))
	for name, ref := range users {
		out[Subject{Kind: ref.Kind, Name: name}] = store.RoleBindingKey{UserID: &ref.ID}
	}
	for slug, id := range groups {
		out[Subject{Kind: string(store.RoleBindingSubjectGroup), Name: slug}] = store.RoleBindingKey{GroupID: &id}
	}
	return out, nil
}

func validateEntries(ctx context.Context, tx store.Store, t SetTarget, entries []Entry) ([]store.RoleBindingKey, map[string]string, error) {
	errs := map[string]string{}
	subjects, err := resolveSubjects(ctx, tx, entries)
	if err != nil {
		return nil, nil, err
	}
	keys := make([]store.RoleBindingKey, len(entries))
	seen := map[Entry]int{}
	for i, e := range entries {
		switch store.RoleBindingSubject(e.Subject.Kind) {
		case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount, store.RoleBindingSubjectGroup:
		default:
			errs[EntryField(i, "subject")] = "subject kind must be 'user', 'service_account' or 'group'"
			continue
		}
		if e.Subject.Name == "" {
			errs[EntryField(i, "subject")] = "subject name is required"
			continue
		}
		if e.Role == "" {
			errs[EntryField(i, "role")] = "role is required"
			continue
		}
		if first, dup := seen[e]; dup {
			errs[EntryField(i, "role")] = fmt.Sprintf("the same binding as role_bindings[%d]", first)
			continue
		}
		seen[e] = i
		_, known, err := rbac.ResolveRole(ctx, tx, string(t.Object), e.Role)
		if err != nil {
			return nil, nil, err
		}
		if !known {
			errs[EntryField(i, "role")] = fmt.Sprintf("unknown %s role: %q", t.What, e.Role)
			continue
		}
		key, found := subjects[e.Subject]
		if !found {
			errs[EntryField(i, "subject")] = fmt.Sprintf("%s %q not found", strings.ReplaceAll(e.Subject.Kind, "_", " "), e.Subject.Name)
			continue
		}
		key.ObjectID, key.Role = t.ObjectID, e.Role
		keys[i] = key
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}
	return keys, nil, nil
}

func bindingKey(k store.RoleBindingKey) string {
	switch {
	case k.UserID != nil:
		return fmt.Sprintf("u%d:%s", *k.UserID, k.Role)
	case k.GroupID != nil:
		return fmt.Sprintf("g%d:%s", *k.GroupID, k.Role)
	}
	return ""
}

func rowKey(objectID int64, r store.RoleBindingRow) store.RoleBindingKey {
	key := store.RoleBindingKey{ObjectID: objectID, Role: r.Role}
	if r.GroupID != nil {
		key.GroupID = r.GroupID
	} else {
		key.UserID = r.UserID
	}
	return key
}

func (t SetTarget) mutation(key store.RoleBindingKey, subject Subject) Mutation {
	return Mutation{Object: t.Object, Key: key, Slug: t.Slug, Subject: subject, Actor: audit.ActorFrom(t.Authority.Caller)}
}

func (t SetTarget) requireCovers(ctx context.Context, tx store.Store, held []string, action audit.Action, mutations []Mutation, refused *audit.Event) error {
	checked := map[string]bool{}
	for _, m := range mutations {
		if checked[m.Key.Role] {
			continue
		}
		checked[m.Key.Role] = true
		if err := rbac.RequireCoversRole(ctx, tx, string(t.Object), t.Slug, held, m.Key.Role); err != nil {
			*refused = m.event(action)
			return err
		}
	}
	return nil
}

func events(mutations []Mutation, action audit.Action) []audit.Event {
	out := make([]audit.Event, len(mutations))
	for i, m := range mutations {
		out[i] = m.event(action)
	}
	return out
}

var (
	errInvalidEntries = errors.New("rolebinding: invalid entries")
	errSubjectGone    = errors.New("rolebinding: a subject of the list was deleted")
)

func Set(ctx context.Context, rec *audit.Recorder, s audit.TxStore, t SetTarget, in SetInput) (SetResult, map[string]string, error) {
	if len(in.Entries) > MaxSetEntries {
		return SetResult{}, map[string]string{"role_bindings": fmt.Sprintf("at most %d bindings", MaxSetEntries)}, nil
	}
	grantAction, revokeAction := Actions(t.Object)
	validateOnly := conditional.ValidateOnly(ctx)
	refused := audit.Event{
		Action: grantAction, Actor: audit.ActorFrom(t.Authority.Caller), Target: AuditTarget(t.Object, t.ObjectID, t.Slug),
	}
	var out SetResult
	var fieldErrs map[string]string
	err := audit.InTx(ctx, s, func(tx store.Store) error {
		keys, errs, err := validateEntries(ctx, tx, t, in.Entries)
		if err != nil {
			return err
		}
		if len(errs) > 0 {
			fieldErrs = errs
			return errInvalidEntries
		}
		if err := tx.LockRoleBindings(ctx, t.Object, t.ObjectID); err != nil {
			return err
		}
		current, err := tx.ListAllRoleBindings(ctx, t.Object, t.ObjectID)
		if err != nil {
			return err
		}
		revision := revisionOf(current)
		if in.Revision != "" && in.Revision != revision {
			return ErrRevisionMismatch
		}
		wanted := make(map[string]bool, len(keys))
		for _, k := range keys {
			wanted[bindingKey(k)] = true
		}
		have := make(map[string]bool, len(current))
		var revoke, grant []Mutation
		var revokeRows []store.RoleBindingRow
		for _, r := range current {
			key := rowKey(t.ObjectID, r)
			have[bindingKey(key)] = true
			if !wanted[bindingKey(key)] {
				revokeRows = append(revokeRows, r)
				revoke = append(revoke, t.mutation(key, Subject{Kind: r.SubjectKind, Name: r.SubjectName}))
			}
		}
		var grantKeys []store.RoleBindingKey
		var grantRoles []string
		for i, k := range keys {
			if !have[bindingKey(k)] {
				grantKeys = append(grantKeys, k)
				grantRoles = append(grantRoles, k.Role)
				grant = append(grant, t.mutation(k, in.Entries[i].Subject))
			}
		}
		slices.Sort(grantRoles)
		for _, role := range slices.Compact(grantRoles) {
			if err := lockCustomRole(ctx, tx, t.Object, role); err != nil {
				return err
			}
		}
		fresh := rbac.WithRoleBook(ctx)
		held, err := t.Authority.heldFor(fresh, tx, t.Object)
		if err != nil {
			return err
		}
		if err := t.requireCovers(fresh, tx, held, revokeAction, revoke, &refused); err != nil {
			return err
		}
		if err := t.requireCovers(fresh, tx, held, grantAction, grant, &refused); err != nil {
			return err
		}
		uids := make([]string, len(revokeRows))
		for i, r := range revokeRows {
			if err := managed.Check(ctx, r.ManagedBy); err != nil {
				return err
			}
			uids[i] = r.UID
		}
		gone, err := tx.RevokeRoleBindings(ctx, t.Object, t.ObjectID, uids)
		if err != nil {
			return err
		}
		removed := make(map[string]bool, len(gone))
		for _, uid := range gone {
			removed[uid] = true
		}
		var revoked []Mutation
		for i, r := range revokeRows {
			if removed[r.UID] {
				revoked = append(revoked, revoke[i])
				out.Revoked = append(out.Revoked, FromRow(r))
			}
		}
		if err := rec.RecordAll(ctx, tx, events(revoked, revokeAction)); err != nil {
			return err
		}
		if err := tx.GrantRoleBindings(ctx, t.Object, t.ObjectID, grantKeys); err != nil {
			return err
		}
		if err := rec.RecordAll(ctx, tx, events(grant, grantAction)); err != nil {
			return err
		}
		var denied *rbac.DeniedError
		if _, err := t.Authority.Held(fresh, tx); errors.As(err, &denied) {
			return &LosesAccessError{What: t.What + " role bindings"}
		} else if err != nil {
			return err
		}
		after, err := tx.ListAllRoleBindings(ctx, t.Object, t.ObjectID)
		if err != nil {
			return err
		}
		stored := make(map[string]Binding, len(after))
		for _, r := range after {
			k, b := bindingKey(rowKey(t.ObjectID, r)), FromRow(r)
			if validateOnly && !have[k] {
				b = Binding{Subject: b.Subject, Role: b.Role}
			}
			stored[k] = b
			out.Bindings = append(out.Bindings, b)
		}
		for _, k := range grantKeys {
			b, ok := stored[bindingKey(k)]
			if !ok {
				return errSubjectGone
			}
			out.Granted = append(out.Granted, b)
		}
		out.Revision = revisionOf(after)
		if validateOnly {
			out.Revision = revision
		}
		return nil
	})
	switch {
	case errors.Is(err, errInvalidEntries):
		return SetResult{}, fieldErrs, nil
	case errors.Is(err, ErrRoleGone):
		return SetResult{}, map[string]string{"role_bindings": "a role of the list was deleted meanwhile"}, nil
	case errors.Is(err, errSubjectGone):
		return SetResult{}, map[string]string{"role_bindings": "a subject of the list was deleted meanwhile"}, nil
	case err != nil:
		rec.Refused(ctx, s, err, refused)
		return SetResult{}, nil, err
	}
	return out, nil, nil
}

func revisionOf(rows []store.RoleBindingRow) string {
	uids := make([]string, len(rows))
	for i, r := range rows {
		uids[i] = r.UID
	}
	return store.ListRevision(uids)
}
