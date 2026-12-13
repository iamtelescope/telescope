package rbac

import (
	"slices"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

func sortedSet(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	slices.Sort(out)
	return out
}

func intersect(perms, allowed []string) []string {
	out := make([]string, 0, len(perms))
	for _, p := range perms {
		if slices.Contains(allowed, p) {
			out = append(out, p)
		}
	}
	return out
}

func scopeObjects(caller model.Principal, kind string) (common.ObjectScope, bool) {
	if caller.TokenScope == nil {
		return common.ObjectScope{}, false
	}
	switch kind {
	case RoleKindSource:
		return caller.TokenScope.Sources, true
	case RoleKindConnection:
		return caller.TokenScope.Connections, true
	case RoleKindServiceAccount:
		return caller.TokenScope.ServiceAccounts, true
	}
	return common.ObjectScope{}, true
}

func scopeObjectPermissions(caller model.Principal, kind string, id int64, perms []string) []string {
	objects, scoped := scopeObjects(caller, kind)
	if !scoped {
		return perms
	}
	return intersect(perms, objects.Permissions(id))
}

func scopeVisibility(caller model.Principal, kind, perm string, v store.Visibility) store.Visibility {
	objects, scoped := scopeObjects(caller, kind)
	if !scoped || slices.Contains(objects.All, perm) {
		return v
	}
	ids := []int64{}
	for id, perms := range objects.ByID {
		if slices.Contains(perms, perm) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	v.Restrict = true
	v.IDs = ids
	return v
}
