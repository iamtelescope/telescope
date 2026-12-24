package rbac

import (
	"context"
	"errors"
	"fmt"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/listing"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

func (svc *service) ListGlobalRoleBindings(ctx context.Context, caller model.Principal, q rolebinding.Query) (listing.Result[rolebinding.Binding], error) {
	if err := svc.require(ctx, caller, rbac.PermGrantGlobalRole); err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	params, err := rolebinding.Params(store.RoleBindingObjectGlobal, 0, q)
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	rows, total, err := svc.store.ListGlobalRoleBindingsPage(ctx, params)
	if err != nil {
		return listing.Result[rolebinding.Binding]{}, err
	}
	out := make([]rolebinding.Binding, 0, len(rows))
	for _, r := range rows {
		out = append(out, rolebinding.FromRow(r))
	}
	return listing.Result[rolebinding.Binding]{Items: out, Total: total}, nil
}

func validateGlobalMutation(s rolebinding.Subject, role string, known bool) FieldErrors {
	errs := FieldErrors{}
	switch store.RoleBindingSubject(s.Kind) {
	case store.RoleBindingSubjectUser, store.RoleBindingSubjectServiceAccount, store.RoleBindingSubjectGroup:
	default:
		errs["subject"] = "subject kind must be 'user', 'service_account' or 'group'"
	}
	if s.Name == "" {
		errs["subject"] = "subject name is required"
	}
	if role == "" {
		errs["role"] = "role is required"
	} else if !known {
		errs["role"] = fmt.Sprintf("unknown global role: %q", role)
	}
	return errs
}

func (svc *service) globalRoleKey(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, action audit.Action) (store.RoleBindingKey, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGrantGlobalRole, action, globalTarget); err != nil {
		return store.RoleBindingKey{}, nil, err
	}
	_, known, err := rbac.ResolveRole(ctx, svc.store, rbac.RoleKindGlobal, role)
	if err != nil {
		return store.RoleBindingKey{}, nil, err
	}
	if errs := validateGlobalMutation(s, role, known); len(errs) > 0 {
		return store.RoleBindingKey{}, errs, nil
	}
	key, msg, err := rolebinding.Resolve(ctx, svc.store, 0, s, role)
	if err != nil {
		return store.RoleBindingKey{}, nil, err
	}
	if msg != "" {
		return store.RoleBindingKey{}, FieldErrors{"subject": msg}, nil
	}
	return key, nil, nil
}

func (svc *service) GrantGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (rolebinding.Binding, bool, FieldErrors, error) {
	key, errs, err := svc.globalRoleKey(ctx, caller, s, role, audit.GlobalRoleGrant)
	if errs != nil || err != nil {
		return rolebinding.Binding{}, false, errs, err
	}
	stored, created, err := rolebinding.GrantAs(ctx, svc.audit, svc.store, globalAuthority(caller), globalMutation(caller, s, key, opts))
	if errors.Is(err, rolebinding.ErrRoleGone) {
		return rolebinding.Binding{}, false, FieldErrors{"role": fmt.Sprintf("unknown global role: %q", role)}, nil
	}
	if err != nil {
		return rolebinding.Binding{}, false, nil, permissionError(err, rbac.PermGrantGlobalRole)
	}
	return rolebinding.FromRow(stored), created, nil, nil
}

func (svc *service) RevokeGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string, opts rolebinding.Options) (FieldErrors, error) {
	key, errs, err := svc.globalRoleKey(ctx, caller, s, role, audit.GlobalRoleRevoke)
	if errs != nil || err != nil {
		return errs, err
	}
	_, err = rolebinding.RevokeAs(ctx, svc.audit, svc.store, globalAuthority(caller), globalMutation(caller, s, key, opts))
	return nil, permissionError(err, rbac.PermGrantGlobalRole)
}

func globalAuthority(caller model.Principal) rolebinding.Authority {
	return rolebinding.Authority{Caller: caller, Held: func(ctx context.Context, tx store.Store) ([]string, error) {
		if err := rbac.RequireGlobalPermission(ctx, tx, caller, rbac.PermGrantGlobalRole); err != nil {
			return nil, err
		}
		return rbac.GlobalPermissionsFor(ctx, tx, caller)
	}}
}

func permissionError(err error, perm string) error {
	var denied *rbac.DeniedError
	if errors.As(err, &denied) {
		return Forbidden(ErrForbidden, perm)
	}
	return err
}

func globalMutation(caller model.Principal, s rolebinding.Subject, key store.RoleBindingKey, opts rolebinding.Options) rolebinding.Mutation {
	return rolebinding.Mutation{Object: store.RoleBindingObjectGlobal, Key: key, Subject: s, Actor: audit.ActorFrom(caller), Options: opts}
}

func legacyGlobalError(s rolebinding.Subject, errs FieldErrors, err error) error {
	if err != nil {
		return err
	}
	if _, ok := errs["role"]; ok {
		return ErrUnknownGlobalRole
	}
	if len(errs) > 0 {
		if s.Kind == string(store.RoleBindingSubjectGroup) {
			return ErrGroupNotFound
		}
		return ErrUserNotFound
	}
	return nil
}

func (svc *service) GrantGlobalRoleToGroup(ctx context.Context, caller model.Principal, slug string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectGroup), Name: slug}
	_, _, errs, err := svc.GrantGlobalRole(ctx, caller, s, role, rolebinding.Options{})
	return legacyGlobalError(s, errs, err)
}

func (svc *service) RevokeGlobalRoleFromGroup(ctx context.Context, caller model.Principal, slug string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectGroup), Name: slug}
	errs, err := svc.RevokeGlobalRole(ctx, caller, s, role, rolebinding.Options{})
	return legacyGlobalError(s, errs, err)
}

func (svc *service) GrantGlobalRoleToUser(ctx context.Context, caller model.Principal, username string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectUser), Name: username}
	_, _, errs, err := svc.GrantGlobalRole(ctx, caller, s, role, rolebinding.Options{})
	return legacyGlobalError(s, errs, err)
}

func (svc *service) RevokeGlobalRoleFromUser(ctx context.Context, caller model.Principal, username string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectUser), Name: username}
	errs, err := svc.RevokeGlobalRole(ctx, caller, s, role, rolebinding.Options{})
	return legacyGlobalError(s, errs, err)
}

func (svc *service) GlobalRoleBindingRevision(ctx context.Context, caller model.Principal) (string, error) {
	if err := svc.require(ctx, caller, rbac.PermGrantGlobalRole); err != nil {
		return "", err
	}
	return svc.store.RoleBindingRevision(ctx, store.RoleBindingObjectGlobal, 0)
}

func (svc *service) SetGlobalRoleBindings(ctx context.Context, caller model.Principal, in rolebinding.SetInput) (rolebinding.SetResult, FieldErrors, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGrantGlobalRole, audit.GlobalRoleGrant, globalTarget); err != nil {
		return rolebinding.SetResult{}, nil, err
	}
	res, errs, err := rolebinding.Set(ctx, svc.audit, svc.store, globalSet(caller), in)
	return res, errs, permissionError(err, rbac.PermGrantGlobalRole)
}

func globalSet(caller model.Principal) rolebinding.SetTarget {
	return rolebinding.SetTarget{
		Object:    store.RoleBindingObjectGlobal,
		Authority: globalAuthority(caller),
		What:      "global",
	}
}

func (svc *service) SetGlobalRoleBindingManager(ctx context.Context, caller model.Principal, uid, manager string) (rolebinding.Binding, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGrantGlobalRole, audit.GlobalRoleGrant, globalTarget); err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManager(ctx, svc.audit, svc.store, globalSet(caller), uid, manager)
	return b, permissionError(err, rbac.PermGrantGlobalRole)
}

func (svc *service) SetGlobalRoleManager(ctx context.Context, caller model.Principal, s rolebinding.Subject, role, manager string) (rolebinding.Binding, error) {
	if err := svc.mayChange(ctx, caller, rbac.PermGrantGlobalRole, audit.GlobalRoleGrant, globalTarget); err != nil {
		return rolebinding.Binding{}, err
	}
	b, err := rolebinding.SetManagerOf(ctx, svc.audit, svc.store, globalSet(caller), s, role, manager)
	return b, permissionError(err, rbac.PermGrantGlobalRole)
}
