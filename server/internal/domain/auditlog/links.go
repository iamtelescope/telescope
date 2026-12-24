package auditlog

import (
	"context"
	"slices"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

type Links struct {
	Actor   bool
	Target  bool
	Subject bool
}

var linkedKinds = []string{
	audit.TargetConnection, audit.TargetSource, audit.TargetServiceAccount,
	audit.TargetUser, audit.TargetGroup, audit.TargetRole,
}

func (svc *service) links(ctx context.Context, caller model.Principal, events []store.AuditEvent) ([]Links, error) {
	ids := map[string][]int64{}
	note := func(kind string, id *int64) {
		if id != nil && !slices.Contains(ids[kind], *id) {
			ids[kind] = append(ids[kind], *id)
		}
	}
	for _, e := range events {
		note(e.ActorKind, e.ActorID)
		note(e.TargetKind, e.TargetID)
		note(deref(e.SubjectKind), e.SubjectID)
	}
	open := map[string]map[int64]string{}
	for _, kind := range linkedKinds {
		if len(ids[kind]) == 0 {
			continue
		}
		readable, err := svc.readable(ctx, caller, kind, ids[kind])
		if err != nil {
			return nil, err
		}
		if len(readable) == 0 {
			continue
		}
		if open[kind], err = svc.store.ListAuditObjectNames(ctx, kind, readable); err != nil {
			return nil, err
		}
	}
	opens := func(kind string, id *int64, name string) bool {
		if id == nil {
			return false
		}
		current, ok := open[kind][*id]
		return ok && current == name
	}
	out := make([]Links, len(events))
	for i, e := range events {
		out[i] = Links{
			Actor:   opens(e.ActorKind, e.ActorID, e.ActorName),
			Target:  opens(e.TargetKind, e.TargetID, e.TargetSlug),
			Subject: opens(deref(e.SubjectKind), e.SubjectID, deref(e.SubjectName)),
		}
	}
	return out, nil
}

func (svc *service) readable(ctx context.Context, caller model.Principal, kind string, ids []int64) ([]int64, error) {
	var perms map[int64][]string
	var err error
	switch kind {
	case audit.TargetSource:
		perms, err = rbac.ComputeSourcePermissionsBulk(ctx, svc.store, caller, ids)
	case audit.TargetConnection:
		perms, err = rbac.ComputeConnectionPermissionsBulk(ctx, svc.store, caller, ids)
	case audit.TargetServiceAccount:
		perms, err = rbac.ComputeServiceAccountPermissionsBulk(ctx, svc.store, caller, ids)
	default:
		global, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
		if err != nil {
			return nil, err
		}
		need := map[string]string{
			audit.TargetUser:  rbac.PermGlobalReadUser,
			audit.TargetGroup: rbac.PermGlobalReadGroup,
			audit.TargetRole:  rbac.PermGlobalReadRole,
		}[kind]
		if !slices.Contains(global, need) {
			return nil, nil
		}
		return ids, nil
	}
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(ids), func(id int64) bool {
		return !slices.Contains(perms[id], rbac.PermSourceRead)
	}), nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
