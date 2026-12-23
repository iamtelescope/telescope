package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func (svc *service) CreateGroup(ctx context.Context, caller model.Principal, in CreateGroupInput) (Group, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalCreateGroup, audit.GroupCreate, func() audit.Target { return audit.Requested(audit.TargetGroup, strings.TrimSpace(in.Slug)) }); err != nil {
		return Group{}, nil, err
	}
	errs := FieldErrors{}
	clean, problem := validateGroupName(in.Name, groupNameMax)
	if problem != "" {
		errs["name"] = problem
	}
	slug := strings.TrimSpace(in.Slug)
	if slug != "" {
		if err := common.ValidateSlug(slug); err != nil {
			errs["slug"] = err.Error()
		}
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		errs[managed.Field] = err.Error()
	}
	if len(errs) > 0 {
		return Group{}, errs, nil
	}
	if slug == "" {
		generated, err := common.GenerateSlug(ctx, clean, "grp", svc.store.GroupSlugExists)
		if err != nil {
			return Group{}, nil, err
		}
		slug = generated
	}
	var created Group
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		g, err := tx.CreateGroup(ctx, slug, clean)
		if err != nil {
			return err
		}
		if label := managed.Initial(in.ManagedBy); label != "" {
			if err := tx.SetGroupManagedBy(ctx, g.ID, label); err != nil {
				return err
			}
			g.ManagedBy = label
		}
		if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.GroupCreate, Actor: audit.ActorFrom(caller), Target: groupTarget(g)},
			nil, projectGroup(g)); err != nil {
			return err
		}
		created, err = loadGroup(ctx, tx, caller, g.ID)
		return err
	})
	if errors.Is(err, store.ErrGroupSlugTaken) {
		return Group{}, nil, ErrGroupSlugTaken
	}
	if err != nil {
		return Group{}, nil, err
	}
	return svc.withOIDC(created), nil, nil
}

func (svc *service) UpdateGroupName(ctx context.Context, caller model.Principal, slug, name, etag string) (Group, FieldErrors, error) {
	return svc.UpdateGroup(ctx, caller, slug, UpdateGroupInput{Name: &name, Etag: etag})
}

func (svc *service) UpdateGroup(ctx context.Context, caller model.Principal, slug string, in UpdateGroupInput) (Group, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalEditGroup, audit.GroupUpdate, svc.groupBySlug(ctx, slug)); err != nil {
		return Group{}, nil, err
	}
	var clean string
	if in.Name != nil {
		var problem string
		if clean, problem = validateGroupName(*in.Name, groupNameMax); problem != "" {
			return Group{}, FieldErrors{"name": problem}, nil
		}
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		return Group{}, FieldErrors{managed.Field: err.Error()}, nil
	}
	id, err := svc.groupID(ctx, slug)
	if err != nil {
		return Group{}, nil, err
	}
	var g Group
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGroup(ctx, id); err != nil {
			return err
		}
		before, err := tx.GetGroupByID(ctx, id)
		if err != nil {
			return err
		}
		if err := conditional.Check(in.Etag, before.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, before.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		after := before
		if in.Name != nil {
			after.Name = clean
		}
		after.ManagedBy = label
		if after.Name != before.Name {
			if err := tx.UpdateGroupName(ctx, id, after.Name); err != nil {
				return err
			}
		}
		if after.ManagedBy != before.ManagedBy {
			if err := tx.SetGroupManagedBy(ctx, id, after.ManagedBy); err != nil {
				return err
			}
		}
		if after.Name != before.Name || after.ManagedBy != before.ManagedBy {
			if err := svc.audit.Change(ctx, tx, audit.Event{Action: audit.GroupUpdate, Actor: audit.ActorFrom(caller), Target: groupTarget(before)},
				projectGroup(before), projectGroup(after)); err != nil {
				return err
			}
		}
		g, err = loadGroup(ctx, tx, caller, id)
		return err
	})
	if errors.Is(err, store.ErrNotFound) {
		return Group{}, nil, ErrGroupNotFound
	}
	if err != nil {
		return Group{}, nil, err
	}
	return svc.withOIDC(g), nil, nil
}

func memberField(i int, part string) string {
	return fmt.Sprintf("members[%d].%s", i, part)
}

func refIDs(refs []store.UserRef) []int64 {
	out := make([]int64, len(refs))
	for i, ref := range refs {
		out[i] = ref.ID
	}
	return out
}

func (svc *service) changeableIDs(ctx context.Context, slug string, members []rolebinding.Subject, strict bool) ([]int64, FieldErrors, error) {
	refs, errs, err := svc.memberRefs(ctx, members, strict)
	if errs != nil || err != nil {
		return nil, errs, err
	}
	for _, ref := range refs {
		if ref.Provider != "" && slices.Contains(svc.oidcGroups[slug], ref.Provider) {
			return nil, nil, ErrOIDCManagedGroup
		}
	}
	return refIDs(refs), nil, nil
}

func (svc *service) memberRefs(ctx context.Context, members []rolebinding.Subject, strict bool) ([]store.UserRef, FieldErrors, error) {
	errs := FieldErrors{}
	if strict && len(members) == 0 {
		errs["members"] = "at least one member is required"
	}
	names := make([]string, 0, len(members))
	for i, m := range members {
		switch store.RoleBindingSubject(m.Kind) {
		case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount:
		case "":
			if strict {
				errs[memberField(i, "kind")] = "member kind is required"
				continue
			}
		case store.RoleBindingSubjectGroup:
			errs[memberField(i, "kind")] = "a group cannot be a member of a group"
			continue
		default:
			errs[memberField(i, "kind")] = "member kind must be 'user' or 'service_account'"
			continue
		}
		if m.Name == "" {
			errs[memberField(i, "name")] = "member name is required"
			continue
		}
		names = append(names, m.Name)
	}
	refs, err := svc.store.GetUserRefsByUsernames(ctx, names)
	if err != nil {
		return nil, nil, err
	}
	found := make([]store.UserRef, 0, len(members))
	for i, m := range members {
		if _, bad := errs[memberField(i, "kind")]; bad {
			continue
		}
		if _, bad := errs[memberField(i, "name")]; bad {
			continue
		}
		ref, ok := refs[m.Name]
		if !ok || (m.Kind != "" && ref.Kind != m.Kind) {
			what := "user"
			if m.Kind == string(store.RoleBindingSubjectServiceAccount) {
				what = "service account"
			}
			errs[memberField(i, "name")] = fmt.Sprintf("%s %q not found", what, m.Name)
			continue
		}
		found = append(found, ref)
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}
	return found, nil, nil
}

func (svc *service) AddGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, requireNew bool) ([]GroupMember, FieldErrors, error) {
	return svc.addMembers(ctx, caller, slug, members, true, requireNew)
}

func (svc *service) RemoveGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, uids []string) (FieldErrors, error) {
	return svc.removeMembers(ctx, caller, slug, members, true, uids)
}

func (svc *service) addMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, strict, requireNew bool) ([]GroupMember, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalManageMembersGroup, audit.GroupMemberAdd, svc.groupBySlug(ctx, slug)); err != nil {
		return nil, nil, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	ids, errs, err := svc.changeableIDs(ctx, slug, members, strict)
	if errs != nil || err != nil {
		return nil, errs, err
	}
	stored, err := svc.changeMembers(ctx, caller, groupID, ids, memberChange{add: true, requireNew: requireNew})
	var cycle *store.ServiceAccountCycleError
	if errors.As(err, &cycle) {
		return nil, nil, &CycleError{Message: rbac.CycleMessage(cycle.Actor, cycle.Target)}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, ErrGroupNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return stored, nil, nil
}

func (svc *service) removeMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, strict bool, uids []string) (FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalManageMembersGroup, audit.GroupMemberRemove, svc.groupBySlug(ctx, slug)); err != nil {
		return nil, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return nil, err
	}
	ids, errs, err := svc.changeableIDs(ctx, slug, members, strict)
	if errs != nil || err != nil {
		return errs, err
	}
	_, err = svc.changeMembers(ctx, caller, groupID, ids, memberChange{uids: uids})
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrGroupNotFound
	}
	return nil, err
}

func usernamesAsMembers(usernames []string) []rolebinding.Subject {
	out := make([]rolebinding.Subject, 0, len(usernames))
	for _, name := range usernames {
		out = append(out, rolebinding.Subject{Name: name})
	}
	return out
}

func legacyMemberError(errs FieldErrors, err error) error {
	if err != nil {
		return err
	}
	for _, msg := range errs {
		return fmt.Errorf("%w: %s", ErrUserNotFound, msg)
	}
	return nil
}

func (svc *service) AddUsersToGroup(ctx context.Context, caller model.Principal, slug string, usernames []string) error {
	_, errs, err := svc.addMembers(ctx, caller, slug, usernamesAsMembers(usernames), false, false)
	return legacyMemberError(errs, err)
}

func (svc *service) RemoveUsersFromGroup(ctx context.Context, caller model.Principal, slug string, usernames []string) error {
	return legacyMemberError(svc.removeMembers(ctx, caller, slug, usernamesAsMembers(usernames), false, nil))
}

type memberChange struct {
	add        bool
	requireNew bool
	uids       []string
}

func (svc *service) changeMembers(ctx context.Context, caller model.Principal, groupID int64, ids []int64, change memberChange) ([]GroupMember, error) {
	attempt := audit.GroupMemberAdd
	if !change.add {
		attempt = audit.GroupMemberRemove
	}
	var g store.Group
	var stored []GroupMember
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if change.add {
			if err := tx.LockServiceAccountGraph(ctx); err != nil {
				return err
			}
		}
		if err := tx.LockGroup(ctx, groupID); err != nil {
			return err
		}
		var err error
		g, err = tx.GetGroupByID(ctx, groupID)
		if err != nil {
			return err
		}
		if err := managed.Check(ctx, g.ManagedBy); err != nil {
			return err
		}
		if err := rbac.RequireGlobalPermission(rbac.WithRoleBook(ctx), tx, caller, rbac.PermGlobalManageMembersGroup); err != nil {
			return err
		}
		if err := requireCoversGroup(ctx, tx, caller, groupID); err != nil {
			return err
		}
		before, err := tx.ListGroupMemberRefs(ctx, groupID)
		if err != nil {
			return err
		}
		if change.add && change.requireNew {
			for _, m := range before {
				if slices.Contains(ids, m.ID) {
					return ErrAlreadyMember
				}
			}
		}
		if !change.add && change.uids != nil {
			ids = memberIDsWithUID(before, ids, change.uids)
		}
		if change.add {
			err = tx.AddUsersToGroup(ctx, groupID, ids)
		} else {
			err = tx.RemoveUsersFromGroup(ctx, groupID, ids)
		}
		if err != nil {
			return err
		}
		after, err := tx.ListGroupMemberRefs(ctx, groupID)
		if err != nil {
			return err
		}
		action, changed := audit.GroupMemberAdd, missingFrom(after, before)
		if !change.add {
			action, changed = audit.GroupMemberRemove, missingFrom(before, after)
		}
		if err := svc.recordMembers(ctx, tx, caller, g, action, changed); err != nil {
			return err
		}
		if change.add {
			all, err := tx.ListAllGroupMembers(ctx, groupID)
			if err != nil {
				return err
			}
			for _, m := range all {
				if slices.Contains(ids, m.ID) {
					stored = append(stored, groupMemberFromStore(m))
				}
			}
		}
		return nil
	})
	svc.audit.Refuse(ctx, svc.store, err, caller, attempt, groupTarget(g))
	return stored, permissionError(err, rbac.PermGlobalManageMembersGroup)
}

func (svc *service) recordMembers(ctx context.Context, tx store.Store, caller model.Principal, g store.Group, action audit.Action, changed []store.MemberRef) error {
	actor, target := audit.ActorFrom(caller), groupTarget(g)
	events := make([]audit.Event, len(changed))
	for i, m := range changed {
		events[i] = audit.Event{Action: action, Actor: actor, Target: target, Subject: audit.SubjectOf(m.Kind, m.ID, m.Username)}
	}
	return svc.audit.RecordAll(ctx, tx, events)
}

func memberIDsWithUID(members []store.MemberRef, ids []int64, uids []string) []int64 {
	var out []int64
	for _, m := range members {
		if slices.Contains(ids, m.ID) && slices.ContainsFunc(uids, func(uid string) bool { return strings.EqualFold(uid, m.UID) }) {
			out = append(out, m.ID)
		}
	}
	return out
}

func requireCoversGroup(ctx context.Context, tx store.Store, caller model.Principal, groupID int64) error {
	held, err := rbac.HeldByGroup(ctx, tx, groupID)
	if err != nil {
		return err
	}
	return rbac.RequireCoversBindings(ctx, tx, caller, held)
}

func (svc *service) refuseUncovered(ctx context.Context, caller model.Principal, err error, action audit.Action, target audit.Target) {
	var uncovered *rbac.BindingsNotCoveredError
	if errors.As(err, &uncovered) {
		svc.audit.Refused(ctx, svc.store, err, audit.Event{Action: action, Actor: audit.ActorFrom(caller), Target: target})
	}
}

func missingFrom(all, known []store.MemberRef) []store.MemberRef {
	seen := make(map[int64]bool, len(known))
	for _, m := range known {
		seen[m.ID] = true
	}
	var out []store.MemberRef
	for _, m := range all {
		if !seen[m.ID] {
			out = append(out, m)
		}
	}
	return out
}

type groupAudit struct {
	Slug    string  `json:"slug"`
	Name    string  `json:"name"`
	Manager *string `json:"manager,omitempty"`
}

func projectGroup(g store.Group) groupAudit {
	return groupAudit{Slug: g.Slug, Name: g.Name, Manager: managed.Audit(g.ManagedBy)}
}

func groupTarget(g store.Group) audit.Target {
	return audit.TargetOf(audit.TargetGroup, g.ID, g.Slug)
}
