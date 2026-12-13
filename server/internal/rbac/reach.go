package rbac

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

type ReachStore interface {
	GlobalRBACStore
	ListBindingsHeldBy(ctx context.Context, userID, groupID *int64) ([]store.HeldBinding, error)
}

type Reach struct {
	perms map[string]map[string]struct{}
}

func (r Reach) Has(kind, perm string) bool {
	_, ok := r.perms[kind][perm]
	return ok
}

func (r Reach) Permissions(kind string) []string {
	return sortedSet(r.perms[kind])
}

func (r *Reach) add(kind, perm string) {
	if r.perms == nil {
		r.perms = map[string]map[string]struct{}{}
	}
	if r.perms[kind] == nil {
		r.perms[kind] = map[string]struct{}{}
	}
	r.perms[kind][perm] = struct{}{}
}

var globalToObject = map[string]map[string]string{
	RoleKindSource:         globalToSource,
	RoleKindConnection:     globalToConnection,
	RoleKindServiceAccount: globalToServiceAccount,
}

func scopeReaches(objects common.ObjectScope, perm string) bool {
	if slices.Contains(objects.All, perm) {
		return true
	}
	for _, perms := range objects.ByID {
		if slices.Contains(perms, perm) {
			return true
		}
	}
	return false
}

func ReachOf(ctx context.Context, s ReachStore, caller model.Principal) (Reach, error) {
	var reach Reach
	owner, err := ownerGlobalPermissions(ctx, s, caller)
	if err != nil {
		return Reach{}, err
	}
	for _, p := range owner {
		if caller.TokenScope == nil || slices.Contains(caller.TokenScope.Global, p) {
			reach.add(RoleKindGlobal, p)
		}
		for kind, fromGlobal := range globalToObject {
			perm, ok := fromGlobal[p]
			if !ok {
				continue
			}
			objects, scoped := scopeObjects(caller, kind)
			if !scoped || scopeReaches(objects, perm) {
				reach.add(kind, perm)
			}
		}
	}

	held, err := s.ListBindingsHeldBy(ctx, &caller.ID, nil)
	if err != nil {
		return Reach{}, err
	}
	groupIDs, err := s.ListUserGroupIDs(ctx, caller.ID)
	if err != nil {
		return Reach{}, err
	}
	for _, id := range groupIDs {
		more, err := s.ListBindingsHeldBy(ctx, nil, &id)
		if err != nil {
			return Reach{}, err
		}
		held = append(held, more...)
	}
	for _, b := range held {
		kind := string(b.Object)
		if _, object := globalToObject[kind]; !object || b.ObjectID == nil {
			continue
		}
		perms := map[string]struct{}{}
		if err := expandRole(ctx, s, kind, b.Role, perms); err != nil {
			return Reach{}, err
		}
		for _, p := range scopeObjectPermissions(caller, kind, *b.ObjectID, sortedSet(perms)) {
			reach.add(kind, p)
		}
	}
	return reach, nil
}
