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
	held, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return store.RoleBindingKey{}, nil, err
	}
	if err := rolebinding.RequireCovers(ctx, svc.audit, svc.store, caller, globalMutation(caller, s, key), action, held); err != nil {
		return store.RoleBindingKey{}, nil, err
	}
	return key, nil, nil
}

func (svc *service) GrantGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string) (rolebinding.Binding, bool, FieldErrors, error) {
	key, errs, err := svc.globalRoleKey(ctx, caller, s, role, audit.GlobalRoleGrant)
	if errs != nil || err != nil {
		return rolebinding.Binding{}, false, errs, err
	}
	var stored store.RoleBindingRow
	var created bool
	err = audit.InTx(ctx, svc.store, func(tx store.Store) error {
		stored, created, err = rolebinding.Grant(ctx, svc.audit, tx, globalMutation(caller, s, key))
		return err
	})
	if errors.Is(err, rolebinding.ErrRoleGone) {
		return rolebinding.Binding{}, false, FieldErrors{"role": fmt.Sprintf("unknown global role: %q", role)}, nil
	}
	if err != nil {
		return rolebinding.Binding{}, false, nil, err
	}
	return rolebinding.FromRow(stored), created, nil, nil
}

func (svc *service) RevokeGlobalRole(ctx context.Context, caller model.Principal, s rolebinding.Subject, role string) (FieldErrors, error) {
	key, errs, err := svc.globalRoleKey(ctx, caller, s, role, audit.GlobalRoleRevoke)
	if errs != nil || err != nil {
		return errs, err
	}
	return nil, audit.InTx(ctx, svc.store, func(tx store.Store) error {
		_, err := rolebinding.Revoke(ctx, svc.audit, tx, globalMutation(caller, s, key))
		return err
	})
}

func globalMutation(caller model.Principal, s rolebinding.Subject, key store.RoleBindingKey) rolebinding.Mutation {
	return rolebinding.Mutation{Object: store.RoleBindingObjectGlobal, Key: key, Subject: s, Actor: audit.ActorFrom(caller)}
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
	_, _, errs, err := svc.GrantGlobalRole(ctx, caller, s, role)
	return legacyGlobalError(s, errs, err)
}

func (svc *service) RevokeGlobalRoleFromGroup(ctx context.Context, caller model.Principal, slug string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectGroup), Name: slug}
	errs, err := svc.RevokeGlobalRole(ctx, caller, s, role)
	return legacyGlobalError(s, errs, err)
}

func (svc *service) GrantGlobalRoleToUser(ctx context.Context, caller model.Principal, username string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectUser), Name: username}
	_, _, errs, err := svc.GrantGlobalRole(ctx, caller, s, role)
	return legacyGlobalError(s, errs, err)
}

func (svc *service) RevokeGlobalRoleFromUser(ctx context.Context, caller model.Principal, username string, role string) error {
	s := rolebinding.Subject{Kind: string(store.RoleBindingSubjectUser), Name: username}
	errs, err := svc.RevokeGlobalRole(ctx, caller, s, role)
	return legacyGlobalError(s, errs, err)
}
