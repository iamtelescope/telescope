package rbac

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/model"
	"github.com/iamtelescope/telescope/internal/store"
)

const ReasonNotCovered = audit.ReasonNotCovered

type NotCoveredError struct {
	Kind    string
	Object  string
	Role    string
	Missing []string
	Unknown bool
}

func whereBound(kind, object string) string {
	if kind == RoleKindGlobal {
		return "globally"
	}
	return fmt.Sprintf("on %s %s", strings.ReplaceAll(kind, "_", " "), object)
}

func (e *NotCoveredError) Error() string {
	where := whereBound(e.Kind, e.Object)
	if e.Unknown {
		return fmt.Sprintf("permission denied: role %s %s is not known to this server, so nobody can grant or revoke it", e.Role, where)
	}
	return fmt.Sprintf("permission denied: granting or revoking role %s %s needs every permission it gives; you do not hold %s",
		e.Role, where, strings.Join(e.Missing, ", "))
}

func (e *NotCoveredError) Unwrap() error { return ErrForbidden }

func (e *NotCoveredError) DenialReason() string { return ReasonNotCovered }

func (e *NotCoveredError) DenialDetails() map[string]any {
	return map[string]any{"role": e.Role, "missing_permissions": e.Missing}
}

func Uncovered(held, needed []string) []string {
	out := []string{}
	for _, p := range needed {
		if !slices.Contains(held, p) {
			out = append(out, p)
		}
	}
	return out
}

func withHistoryPair(held, global []string) []string {
	if slices.Contains(global, PermViewAuditLog) && !slices.Contains(held, PermViewHistory) {
		return append(slices.Clone(held), PermViewHistory)
	}
	return held
}

func ObjectHeldForCoverage(ctx context.Context, s GlobalRBACStore, caller model.Principal, held []string) ([]string, error) {
	global, err := GlobalPermissionsFor(ctx, s, caller)
	if err != nil {
		return nil, err
	}
	return withHistoryPair(held, global), nil
}

func needed(role Role) []string {
	return append(slices.Clone(role.Permissions), role.Unknown...)
}

func RequireCoversRole(ctx context.Context, s RoleReader, kind, object string, held []string, slug string) error {
	role, ok, err := ResolveRole(ctx, s, kind, slug)
	if err != nil {
		return err
	}
	if !ok {
		return &NotCoveredError{Kind: kind, Object: object, Role: slug, Missing: []string{}, Unknown: true}
	}
	if missing := Uncovered(held, needed(role)); len(missing) > 0 {
		return &NotCoveredError{Kind: kind, Object: object, Role: slug, Missing: missing}
	}
	return nil
}

type Gap struct {
	Kind    string   `json:"kind"`
	Object  string   `json:"object,omitempty"`
	Role    string   `json:"role"`
	Missing []string `json:"missing_permissions"`
	Unknown bool     `json:"unknown_role,omitempty"`
}

func (g Gap) describe() string {
	if g.Unknown {
		return fmt.Sprintf("role %s %s is not known to this server", g.Role, whereBound(g.Kind, g.Object))
	}
	return fmt.Sprintf("role %s %s needs %s", g.Role, whereBound(g.Kind, g.Object), strings.Join(g.Missing, ", "))
}

type BindingsNotCoveredError struct {
	Shown  []Gap
	Hidden []Gap
}

func (e *BindingsNotCoveredError) Error() string {
	parts := make([]string, 0, len(e.Shown)+1)
	for _, g := range e.Shown {
		parts = append(parts, g.describe())
	}
	if len(e.Hidden) > 0 {
		parts = append(parts, "and it holds access on objects where you cannot grant roles")
	}
	return "permission denied: this changes access you do not hold yourself: " + strings.Join(parts, "; ")
}

func (e *BindingsNotCoveredError) Unwrap() error { return ErrForbidden }

func (e *BindingsNotCoveredError) DenialReason() string { return ReasonNotCovered }

func (e *BindingsNotCoveredError) DenialDetails() map[string]any {
	return map[string]any{"gaps": append(slices.Clone(e.Shown), e.Hidden...)}
}

type CoverageStore interface {
	BulkSourceRBACStore
	ListConnectionRoleBindingsByConnections(ctx context.Context, connIDs []int64) ([]store.ConnectionRoleBinding, error)
	ListServiceAccountRoleBindingsByAccounts(ctx context.Context, accountIDs []int64) ([]store.ServiceAccountRoleBinding, error)
	ListBindingsHeldBy(ctx context.Context, userID, groupID *int64) ([]store.HeldBinding, error)
}

func HeldByGroup(ctx context.Context, s CoverageStore, groupID int64) ([]store.HeldBinding, error) {
	return s.ListBindingsHeldBy(ctx, nil, &groupID)
}

func HeldByUser(ctx context.Context, s CoverageStore, userID int64) ([]store.HeldBinding, error) {
	held, err := s.ListBindingsHeldBy(ctx, &userID, nil)
	if err != nil {
		return nil, err
	}
	groupIDs, err := s.ListUserGroupIDs(ctx, userID)
	if err != nil {
		return nil, err
	}
	for _, id := range groupIDs {
		more, err := s.ListBindingsHeldBy(ctx, nil, &id)
		if err != nil {
			return nil, err
		}
		held = append(held, more...)
	}
	return held, nil
}

func RequireCoversBindings(ctx context.Context, s CoverageStore, caller model.Principal, held []store.HeldBinding) error {
	ctx = WithRoleBook(ctx)
	ids := map[store.RoleBindingObject][]int64{}
	for _, h := range held {
		if h.ObjectID != nil && !slices.Contains(ids[h.Object], *h.ObjectID) {
			ids[h.Object] = append(ids[h.Object], *h.ObjectID)
		}
	}
	global, err := GlobalPermissionsFor(ctx, s, caller)
	if err != nil {
		return err
	}
	sources, err := ComputeSourcePermissionsBulk(ctx, s, caller, ids[store.RoleBindingObjectSource])
	if err != nil {
		return err
	}
	connections, err := ComputeConnectionPermissionsBulk(ctx, s, caller, ids[store.RoleBindingObjectConnection])
	if err != nil {
		return err
	}
	accounts, err := ComputeServiceAccountPermissionsBulk(ctx, s, caller, ids[store.RoleBindingObjectServiceAccount])
	if err != nil {
		return err
	}
	out := &BindingsNotCoveredError{}
	seen := map[string]bool{}
	for _, h := range held {
		kind := string(h.Object)
		key := kind + "/" + h.ObjectSlug + "/" + h.Role
		if seen[key] {
			continue
		}
		seen[key] = true
		perms, grant := global, PermGrantGlobalRole
		if h.ObjectID != nil {
			grant = PermSourceGrant
			switch h.Object {
			case store.RoleBindingObjectSource:
				perms = sources[*h.ObjectID]
			case store.RoleBindingObjectConnection:
				perms = connections[*h.ObjectID]
			case store.RoleBindingObjectServiceAccount:
				perms = accounts[*h.ObjectID]
			}
			perms = withHistoryPair(perms, global)
		}
		gap := Gap{Kind: kind, Object: h.ObjectSlug, Role: h.Role, Missing: []string{}}
		role, ok, err := ResolveRole(ctx, s, kind, h.Role)
		if err != nil {
			return err
		}
		if !ok {
			gap.Unknown = true
		} else if gap.Missing = Uncovered(perms, needed(role)); len(gap.Missing) == 0 {
			continue
		}
		if slices.Contains(perms, grant) {
			out.Shown = append(out.Shown, gap)
		} else {
			out.Hidden = append(out.Hidden, gap)
		}
	}
	if len(out.Shown) == 0 && len(out.Hidden) == 0 {
		return nil
	}
	return out
}

func GlobalGrant(kind string) string {
	switch kind {
	case RoleKindSource:
		return PermGlobalGrantSource
	case RoleKindConnection:
		return PermGlobalGrantConnection
	case RoleKindServiceAccount:
		return PermGlobalGrantServiceAccount
	}
	return PermGrantGlobalRole
}

func GlobalProjection(kind, perm string) string {
	if kind == RoleKindGlobal {
		return perm
	}
	if perm == PermViewHistory {
		return PermViewAuditLog
	}
	from := map[string]map[string]string{
		RoleKindSource:         globalToSource,
		RoleKindConnection:     globalToConnection,
		RoleKindServiceAccount: globalToServiceAccount,
	}[kind]
	for global, p := range from {
		if p == perm {
			return global
		}
	}
	return perm
}

type RoleChangeNotCoveredError struct {
	Kind    string
	Role    string
	Missing []string
}

func (e *RoleChangeNotCoveredError) Error() string {
	where := "globally"
	if e.Kind != RoleKindGlobal {
		where = "on every " + strings.ReplaceAll(e.Kind, "_", " ")
	}
	return fmt.Sprintf("permission denied: changing role %s needs, %s, the right to grant roles and every permission the change touches; you do not hold %s",
		e.Role, where, strings.Join(e.Missing, ", "))
}

func (e *RoleChangeNotCoveredError) Unwrap() error { return ErrForbidden }

func (e *RoleChangeNotCoveredError) DenialReason() string { return ReasonNotCovered }

func (e *RoleChangeNotCoveredError) DenialDetails() map[string]any {
	return map[string]any{"kind": e.Kind, "role": e.Role, "missing_permissions": e.Missing}
}

func RequireCoversRoleChange(ctx context.Context, s GlobalRBACStore, caller model.Principal, kind, slug string, touched []string) error {
	ctx = WithRoleBook(ctx)
	global, err := GlobalPermissionsFor(ctx, s, caller)
	if err != nil {
		return err
	}
	needed := []string{GlobalGrant(kind)}
	for _, p := range touched {
		if g := GlobalProjection(kind, p); !slices.Contains(needed, g) {
			needed = append(needed, g)
		}
	}
	if missing := Uncovered(global, needed); len(missing) > 0 {
		return &RoleChangeNotCoveredError{Kind: kind, Role: slug, Missing: missing}
	}
	return nil
}

type GrantableRole struct {
	Role    Role
	Builtin bool
	Missing []string
}

func GrantableRoles(ctx context.Context, s RoleReader, kind string, held []string) ([]GrantableRole, error) {
	roles := RolesForKind(kind)
	custom, err := CustomRoles(ctx, s, kind)
	if err != nil {
		return nil, err
	}
	for _, r := range custom {
		roles = append(roles, r)
	}
	slices.SortFunc(roles, func(a, b Role) int { return strings.Compare(a.Slug, b.Slug) })
	out := make([]GrantableRole, 0, len(roles))
	for _, r := range roles {
		out = append(out, GrantableRole{Role: r, Builtin: IsBuiltinRole(r.Slug), Missing: Uncovered(held, needed(r))})
	}
	return out, nil
}
