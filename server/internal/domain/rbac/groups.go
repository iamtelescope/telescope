package rbac

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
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
	return created, nil, nil
}

func (svc *service) UpdateGroupName(ctx context.Context, caller model.Principal, slug, name, etag string) (Group, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalEditGroup, audit.GroupUpdate, svc.groupBySlug(ctx, slug)); err != nil {
		return Group{}, nil, err
	}
	clean, problem := validateGroupName(name, groupNameMax)
	if problem != "" {
		return Group{}, FieldErrors{"name": problem}, nil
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
		if err := conditional.Check(etag, before.Etag); err != nil {
			return err
		}
		if before.Name != clean {
			if err := tx.UpdateGroupName(ctx, id, clean); err != nil {
				return err
			}
			after := before
			after.Name = clean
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
	return g, nil, nil
}

func memberField(i int, part string) string {
	return fmt.Sprintf("members[%d].%s", i, part)
}

func (svc *service) memberIDs(ctx context.Context, members []rolebinding.Subject, strict bool) ([]int64, FieldErrors, error) {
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
	ids := make([]int64, 0, len(members))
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
		ids = append(ids, ref.ID)
	}
	if len(errs) > 0 {
		return nil, errs, nil
	}
	return ids, nil, nil
}

func (svc *service) AddGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject) (FieldErrors, error) {
	return svc.addMembers(ctx, caller, slug, members, true)
}

func (svc *service) RemoveGroupMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject) (FieldErrors, error) {
	return svc.removeMembers(ctx, caller, slug, members, true)
}

func (svc *service) addMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, strict bool) (FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalManageMembersGroup, audit.GroupMemberAdd, svc.groupBySlug(ctx, slug)); err != nil {
		return nil, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return nil, err
	}
	ids, errs, err := svc.memberIDs(ctx, members, strict)
	if errs != nil || err != nil {
		return errs, err
	}
	err = svc.changeMembers(ctx, caller, groupID, ids, true)
	var cycle *store.ServiceAccountCycleError
	if errors.As(err, &cycle) {
		return nil, &CycleError{Message: rbac.CycleMessage(cycle.Actor, cycle.Target)}
	}
	if errors.Is(err, store.ErrNotFound) {
		return nil, ErrGroupNotFound
	}
	return nil, err
}

func (svc *service) removeMembers(ctx context.Context, caller model.Principal, slug string, members []rolebinding.Subject, strict bool) (FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalManageMembersGroup, audit.GroupMemberRemove, svc.groupBySlug(ctx, slug)); err != nil {
		return nil, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return nil, err
	}
	ids, errs, err := svc.memberIDs(ctx, members, strict)
	if errs != nil || err != nil {
		return errs, err
	}
	err = svc.changeMembers(ctx, caller, groupID, ids, false)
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
	return legacyMemberError(svc.addMembers(ctx, caller, slug, usernamesAsMembers(usernames), false))
}

func (svc *service) RemoveUsersFromGroup(ctx context.Context, caller model.Principal, slug string, usernames []string) error {
	return legacyMemberError(svc.removeMembers(ctx, caller, slug, usernamesAsMembers(usernames), false))
}

func (svc *service) changeMembers(ctx context.Context, caller model.Principal, groupID int64, ids []int64, add bool) error {
	attempt := audit.GroupMemberAdd
	if !add {
		attempt = audit.GroupMemberRemove
	}
	var g store.Group
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockGroup(ctx, groupID); err != nil {
			return err
		}
		var err error
		g, err = tx.GetGroupByID(ctx, groupID)
		if err != nil {
			return err
		}
		if err := requireCoversGroup(ctx, tx, caller, groupID); err != nil {
			return err
		}
		before, err := tx.ListGroupMemberRefs(ctx, groupID)
		if err != nil {
			return err
		}
		if add {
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
		if !add {
			action, changed = audit.GroupMemberRemove, missingFrom(before, after)
		}
		actor, target := audit.ActorFrom(caller), groupTarget(g)
		for _, m := range changed {
			if _, err := svc.audit.Record(ctx, tx, audit.Event{
				Action: action, Actor: actor, Target: target, Subject: audit.SubjectOf(m.Kind, m.ID, m.Username),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	svc.refuseUncovered(ctx, caller, err, attempt, groupTarget(g))
	return err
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
	Slug string `json:"slug"`
	Name string `json:"name"`
}

func projectGroup(g store.Group) groupAudit {
	return groupAudit{Slug: g.Slug, Name: g.Name}
}

func groupTarget(g store.Group) audit.Target {
	return audit.TargetOf(audit.TargetGroup, g.ID, g.Slug)
}
