package rbac

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func (svc *service) GroupMembersRevision(ctx context.Context, caller model.Principal, slug string) (string, error) {
	if err := svc.require(ctx, caller, rbac.PermGlobalReadGroup); err != nil {
		return "", err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return "", err
	}
	return svc.store.GroupMembersRevision(ctx, groupID)
}

func (svc *service) setMemberIDs(ctx context.Context, members []rolebinding.Subject) ([]int64, FieldErrors, error) {
	if len(members) > rolebinding.MaxSetEntries {
		return nil, FieldErrors{"members": fmt.Sprintf("at most %d members", rolebinding.MaxSetEntries)}, nil
	}
	if len(members) == 0 {
		return nil, nil, nil
	}
	seen := map[rolebinding.Subject]int{}
	for i, m := range members {
		if first, dup := seen[m]; dup {
			return nil, FieldErrors{memberField(i, "name"): fmt.Sprintf("the same member as members[%d]", first)}, nil
		}
		seen[m] = i
	}
	refs, errs, err := svc.memberRefs(ctx, members, true)
	return refIDs(refs), errs, err
}

func (svc *service) SetGroupMembers(ctx context.Context, caller model.Principal, slug string, in MemberSetInput) (MemberSetResult, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalManageMembersGroup, audit.GroupMemberAdd, svc.groupBySlug(ctx, slug)); err != nil {
		return MemberSetResult{}, nil, err
	}
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalReadGroup, audit.GroupMemberAdd, svc.groupBySlug(ctx, slug)); err != nil {
		return MemberSetResult{}, nil, err
	}
	groupID, err := svc.groupID(ctx, slug)
	if err != nil {
		return MemberSetResult{}, nil, err
	}
	if len(svc.oidcGroups[slug]) > 0 {
		return MemberSetResult{}, nil, ErrOIDCManagedGroup
	}
	ids, errs, err := svc.setMemberIDs(ctx, in.Members)
	if errs != nil || err != nil {
		return MemberSetResult{}, errs, err
	}
	var g store.Group
	var out MemberSetResult
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockServiceAccountGraph(ctx); err != nil {
			return err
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
		for _, perm := range []string{rbac.PermGlobalManageMembersGroup, rbac.PermGlobalReadGroup} {
			if err := rbac.RequireGlobalPermission(rbac.WithRoleBook(ctx), tx, caller, perm); err != nil {
				return err
			}
		}
		current, err := tx.ListAllGroupMembers(ctx, groupID)
		if err != nil {
			return err
		}
		uids := make([]string, len(current))
		for i, m := range current {
			uids[i] = m.UID
		}
		revision := store.ListRevision(uids)
		if in.Revision != "" && in.Revision != revision {
			return rolebinding.ErrRevisionMismatch
		}
		var add, remove []int64
		wanted := make(map[int64]bool, len(ids))
		for _, id := range ids {
			wanted[id] = true
		}
		have := make(map[int64]bool, len(current))
		for _, m := range current {
			have[m.ID] = true
			if !wanted[m.ID] {
				remove = append(remove, m.ID)
				out.Removed = append(out.Removed, groupMemberFromStore(m))
			}
		}
		for _, id := range ids {
			if !have[id] {
				add = append(add, id)
			}
		}
		if len(add) > 0 || len(remove) > 0 {
			if err := requireCoversGroup(ctx, tx, caller, groupID); err != nil {
				return err
			}
		}
		before, err := tx.ListGroupMemberRefs(ctx, groupID)
		if err != nil {
			return err
		}
		if err := tx.RemoveUsersFromGroup(ctx, groupID, remove); err != nil {
			return err
		}
		if err := tx.AddUsersToGroup(ctx, groupID, add); err != nil {
			return err
		}
		after, err := tx.ListGroupMemberRefs(ctx, groupID)
		if err != nil {
			return err
		}
		if err := svc.recordMembers(ctx, tx, caller, g, audit.GroupMemberRemove, missingFrom(before, after)); err != nil {
			return err
		}
		if err := svc.recordMembers(ctx, tx, caller, g, audit.GroupMemberAdd, missingFrom(after, before)); err != nil {
			return err
		}
		perms, err := rbac.GlobalPermissionsFor(rbac.WithRoleBook(ctx), tx, caller)
		if err != nil {
			return err
		}
		if !slices.Contains(perms, rbac.PermGlobalManageMembersGroup) {
			return &rolebinding.LosesAccessError{What: "group members"}
		}
		if len(add) > 0 || len(remove) > 0 {
			var uncovered *rbac.BindingsNotCoveredError
			if err := requireCoversGroup(ctx, tx, caller, groupID); errors.As(err, &uncovered) {
				return &rolebinding.LosesAccessError{What: "group members"}
			} else if err != nil {
				return err
			}
		}
		all, err := tx.ListAllGroupMembers(ctx, groupID)
		if err != nil {
			return err
		}
		validateOnly := conditional.ValidateOnly(ctx)
		afterUIDs := make([]string, 0, len(all))
		for _, m := range all {
			gm := groupMemberFromStore(m)
			if !have[m.ID] {
				if validateOnly {
					gm.UID, gm.JoinedAt = "", time.Time{}
				}
				out.Added = append(out.Added, gm)
			}
			out.Members = append(out.Members, gm)
			afterUIDs = append(afterUIDs, m.UID)
		}
		out.Revision = store.ListRevision(afterUIDs)
		if validateOnly {
			out.Revision = revision
		}
		return nil
	})
	svc.audit.Refuse(ctx, svc.store, err, caller, audit.GroupMemberAdd, groupTarget(g))
	var cycle *store.ServiceAccountCycleError
	if errors.As(err, &cycle) {
		return MemberSetResult{}, nil, &CycleError{Message: rbac.CycleMessage(cycle.Actor, cycle.Target)}
	}
	if errors.Is(err, store.ErrNotFound) {
		return MemberSetResult{}, nil, ErrGroupNotFound
	}
	if err != nil {
		return MemberSetResult{}, nil, permissionError(err, rbac.PermGlobalManageMembersGroup)
	}
	return out, nil, nil
}
