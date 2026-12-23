package roles

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/iamtelescope/telescope/internal/common"
	"github.com/iamtelescope/telescope/internal/domain/audit"
	"github.com/iamtelescope/telescope/internal/domain/conditional"
	"github.com/iamtelescope/telescope/internal/domain/managed"
	"github.com/iamtelescope/telescope/internal/domain/model"
	rbacdomain "github.com/iamtelescope/telescope/internal/domain/rbac"
	"github.com/iamtelescope/telescope/internal/domain/rolebinding"
	"github.com/iamtelescope/telescope/internal/rbac"
	"github.com/iamtelescope/telescope/internal/store"
)

const SlugTaken = "a role of this kind with this slug already exists"

var (
	ErrForbidden    = errors.New("roles: forbidden")
	ErrNotFound     = errors.New("roles: not found")
	ErrBuiltin      = errors.New("roles: a built-in role cannot be changed")
	ErrLimitReached = errors.New("roles: the kind has the most custom roles the server allows")
)

const (
	MaxPerKind     = 200
	nameMax        = 64
	descriptionMax = 512
)

type FieldErrors = map[string]string

type Role struct {
	Kind         string
	Slug         string
	Name         string
	Description  string
	Permissions  []string
	BindingCount int
	ManagedBy    string
	Etag         string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

type CreateInput struct {
	Kind        string
	Slug        string
	Name        string
	Description string
	Permissions []string
	ManagedBy   *string
}

type UpdateInput struct {
	Etag        string
	Name        *string
	Description *string
	Permissions *[]string
	ManagedBy   *string
}

type Service interface {
	Create(ctx context.Context, caller model.Principal, in CreateInput) (Role, FieldErrors, error)
	Update(ctx context.Context, caller model.Principal, kind, slug string, in UpdateInput) (Role, FieldErrors, error)
	Delete(ctx context.Context, caller model.Principal, kind, slug, etag string) error
	Editable(ctx context.Context, caller model.Principal, kind string) (Editable, error)
}

type Choice struct {
	Name        string
	Description string
	Operations  []string
	Needs       string
	Allowed     bool
}

type Editable struct {
	Kind        string
	Grant       Choice
	Permissions []Choice
}

type Store interface {
	rbac.GlobalRBACStore
	GetRole(ctx context.Context, kind, slug string) (store.Role, error)
	CountRoleBindings(ctx context.Context, kind, slug string) (int, error)
	WithTx(ctx context.Context, fn func(tx store.Store) error) error
}

func NewService(s Store, rec *audit.Recorder) Service {
	return &service{store: s, audit: rec}
}

type service struct {
	store Store
	audit *audit.Recorder
}

type roleSnapshot struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Permissions map[string]bool `json:"permissions"`
	Manager     *string         `json:"manager,omitempty"`
}

func project(r store.Role) roleSnapshot {
	perms := make(map[string]bool, len(r.Permissions))
	for _, p := range r.Permissions {
		perms[p] = true
	}
	return roleSnapshot{Name: r.Name, Description: r.Description, Permissions: perms, Manager: managed.Audit(r.ManagedBy)}
}

func roleTarget(r store.Role) audit.Target {
	return audit.TargetOf(audit.TargetRole, r.ID, r.Slug)
}

func fromStore(r store.Role) Role {
	return Role{Kind: r.Kind, Slug: r.Slug, Name: r.Name, Description: r.Description,
		Permissions: slices.Clone(r.Permissions), ManagedBy: r.ManagedBy, Etag: r.Etag, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func (svc *service) mayChange(ctx context.Context, caller model.Principal, perm string, ev audit.Event) error {
	err := rbac.RequireGlobalPermission(ctx, svc.store, caller, perm)
	if err != nil {
		svc.audit.Refused(ctx, svc.store, err, ev)
	}
	if errors.Is(err, rbac.ErrForbidden) {
		return rbacdomain.Forbidden(ErrForbidden, perm)
	}
	return err
}

func (svc *service) refuseUncovered(ctx context.Context, err error, ev audit.Event) {
	var uncovered *rbac.RoleChangeNotCoveredError
	if errors.As(err, &uncovered) {
		svc.audit.Refused(ctx, svc.store, err, ev)
	}
}

func validName(raw string) (string, string) {
	name := strings.TrimSpace(raw)
	if name == "" {
		return "", "name is required"
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || common.IsInvisibleRune(r) {
			return "", "name contains invalid characters"
		}
	}
	if utf8.RuneCountInString(name) > nameMax {
		return "", fmt.Sprintf("name must be %d chars or fewer", nameMax)
	}
	return name, ""
}

func validDescription(raw string) (string, string) {
	d := strings.TrimSpace(raw)
	if utf8.RuneCountInString(d) > descriptionMax {
		return "", fmt.Sprintf("description must be %d chars or fewer", descriptionMax)
	}
	return d, ""
}

func validPermissions(kind string, raw []string) ([]string, string) {
	if len(raw) == 0 {
		return nil, "a role gives at least one permission"
	}
	out := []string{}
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if slices.ContainsFunc(rbac.OwnPermissions, func(o rbac.Permission) bool { return o.Name == p }) {
			return nil, fmt.Sprintf("%s belongs to every person and cannot be part of a role", p)
		}
		if !rbac.IsRolePermission(kind, p) {
			return nil, fmt.Sprintf("%s is not a permission of a %s role", p, strings.ReplaceAll(kind, "_", " "))
		}
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	if kind != rbac.RoleKindGlobal && !slices.Contains(out, rbac.PermSourceRead) {
		return nil, "a role on an object always gives read"
	}
	if slices.Contains(out, rbac.PermSourceRawQuery) && !slices.Contains(out, rbac.PermSourceUse) {
		return nil, "raw_query needs use"
	}
	if slices.Contains(out, rbac.PermSourceViewRequestDiagnostics) && !slices.Contains(out, rbac.PermSourceUse) {
		return nil, "view_request_diagnostics needs use"
	}
	slices.Sort(out)
	return out, ""
}

func touched(before, after []string) []string {
	out := []string{}
	for _, p := range before {
		if !slices.Contains(after, p) {
			out = append(out, p)
		}
	}
	for _, p := range after {
		if !slices.Contains(before, p) {
			out = append(out, p)
		}
	}
	return out
}

func (svc *service) Create(ctx context.Context, caller model.Principal, in CreateInput) (Role, FieldErrors, error) {
	attempt := audit.Event{Action: audit.RoleCreate, Actor: audit.ActorFrom(caller),
		Target: audit.Requested(audit.TargetRole, strings.TrimSpace(in.Slug)), Details: map[string]any{"kind": in.Kind}}
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalCreateRole, attempt); err != nil {
		return Role{}, nil, err
	}
	errs := FieldErrors{}
	if !slices.Contains(rbac.RoleKinds(), in.Kind) {
		errs["kind"] = "must be global, source, connection or service_account"
	}
	name, problem := validName(in.Name)
	if problem != "" {
		errs["name"] = problem
	}
	description, problem := validDescription(in.Description)
	if problem != "" {
		errs["description"] = problem
	}
	slug := strings.TrimSpace(in.Slug)
	if slug != "" {
		if err := common.ValidateSlug(slug); err != nil {
			errs["slug"] = err.Error()
		} else if rbac.IsBuiltinRole(slug) {
			errs["slug"] = "the " + rbac.RoleSlugPrefix + " prefix is kept for built-in roles"
		}
	}
	var perms []string
	if errs["kind"] == "" {
		if perms, problem = validPermissions(in.Kind, in.Permissions); problem != "" {
			errs["permissions"] = problem
		}
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		errs[managed.Field] = err.Error()
	}
	if len(errs) > 0 {
		return Role{}, errs, nil
	}
	if slug == "" {
		generated, err := common.GenerateSlug(ctx, name, "role", func(ctx context.Context, s string) (bool, error) {
			_, err := svc.store.GetRole(ctx, in.Kind, s)
			if errors.Is(err, store.ErrNotFound) {
				return rbac.IsBuiltinRole(s), nil
			}
			return err == nil, err
		})
		if err != nil {
			return Role{}, nil, err
		}
		slug = generated
	}
	attempt.Target = audit.Requested(audit.TargetRole, slug)
	if err := rbac.RequireCoversRoleChange(ctx, svc.store, caller, in.Kind, slug, perms); err != nil {
		svc.refuseUncovered(ctx, err, attempt)
		return Role{}, nil, err
	}
	var created store.Role
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		if err := tx.LockRoleKind(ctx, in.Kind); err != nil {
			return err
		}
		existing, err := tx.ListRolesOfKind(ctx, in.Kind)
		if err != nil {
			return err
		}
		if len(existing) >= MaxPerKind {
			return ErrLimitReached
		}
		created, err = tx.CreateRole(ctx, store.CreateRoleParams{Kind: in.Kind, Slug: slug, Name: name, Description: description, Permissions: perms, ManagedBy: managed.Initial(in.ManagedBy)})
		if err != nil {
			return err
		}
		ev := audit.Event{Action: audit.RoleCreate, Actor: audit.ActorFrom(caller), Target: roleTarget(created), Details: map[string]any{"kind": in.Kind}}
		return svc.audit.Change(ctx, tx, ev, nil, project(created))
	})
	switch {
	case errors.Is(err, store.ErrRoleSlugTaken):
		return Role{}, FieldErrors{"slug": SlugTaken}, nil
	case errors.Is(err, store.ErrRoleNameTaken):
		return Role{}, FieldErrors{"name": "a role of this kind with this name already exists"}, nil
	case err != nil:
		return Role{}, nil, err
	}
	return fromStore(created), nil, nil
}

func (svc *service) existing(kind, slug string) error {
	if !rbac.IsBuiltinRole(slug) {
		return nil
	}
	if _, ok := rbac.BuiltinRole(kind, slug); ok {
		return ErrBuiltin
	}
	return ErrNotFound
}

func (svc *service) Update(ctx context.Context, caller model.Principal, kind, slug string, in UpdateInput) (Role, FieldErrors, error) {
	attempt := audit.Event{Action: audit.RoleUpdate, Actor: audit.ActorFrom(caller),
		Target: audit.Requested(audit.TargetRole, slug), Details: map[string]any{"kind": kind}}
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalEditRole, attempt); err != nil {
		return Role{}, nil, err
	}
	if err := svc.existing(kind, slug); err != nil {
		return Role{}, nil, err
	}
	errs := FieldErrors{}
	var name, description string
	var perms []string
	var problem string
	if in.Name != nil {
		if name, problem = validName(*in.Name); problem != "" {
			errs["name"] = problem
		}
	}
	if in.Description != nil {
		if description, problem = validDescription(*in.Description); problem != "" {
			errs["description"] = problem
		}
	}
	if in.Permissions != nil && slices.Contains(rbac.RoleKinds(), kind) {
		if perms, problem = validPermissions(kind, *in.Permissions); problem != "" {
			errs["permissions"] = problem
		}
	}
	if err := managed.Clean(in.ManagedBy); err != nil {
		errs[managed.Field] = err.Error()
	}
	if len(errs) > 0 {
		return Role{}, errs, nil
	}
	var updated store.Role
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		before, err := tx.LockRole(ctx, kind, slug)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		attempt.Target = roleTarget(before)
		if err := conditional.Check(in.Etag, before.Etag); err != nil {
			return err
		}
		label, err := managed.Next(ctx, before.ManagedBy, in.ManagedBy)
		if err != nil {
			return err
		}
		next := store.UpdateRoleParams{ID: before.ID, Name: before.Name, Description: before.Description, Permissions: before.Permissions, ManagedBy: label}
		if in.Name != nil {
			next.Name = name
		}
		if in.Description != nil {
			next.Description = description
		}
		if in.Permissions != nil {
			next.Permissions = perms
		}
		if err := rbac.RequireCoversRoleChange(ctx, tx, caller, kind, slug, touched(before.Permissions, next.Permissions)); err != nil {
			return err
		}
		if next.Name == before.Name && next.Description == before.Description && slices.Equal(next.Permissions, before.Permissions) && next.ManagedBy == before.ManagedBy {
			updated = before
			return nil
		}
		if updated, err = tx.UpdateRole(ctx, next); err != nil {
			return err
		}
		ev := audit.Event{Action: audit.RoleUpdate, Actor: audit.ActorFrom(caller), Target: roleTarget(updated), Details: map[string]any{"kind": kind}}
		return svc.audit.Change(ctx, tx, ev, project(before), project(updated))
	})
	svc.refuseUncovered(ctx, err, attempt)
	switch {
	case errors.Is(err, store.ErrRoleNameTaken):
		return Role{}, FieldErrors{"name": "a role of this kind with this name already exists"}, nil
	case err != nil:
		return Role{}, nil, err
	}
	out := fromStore(updated)
	if out.BindingCount, err = svc.store.CountRoleBindings(ctx, kind, slug); err != nil {
		return Role{}, nil, err
	}
	return out, nil, nil
}

func (svc *service) Delete(ctx context.Context, caller model.Principal, kind, slug, etag string) error {
	attempt := audit.Event{Action: audit.RoleDelete, Actor: audit.ActorFrom(caller),
		Target: audit.Requested(audit.TargetRole, slug), Details: map[string]any{"kind": kind}}
	if err := svc.mayChange(ctx, caller, rbac.PermGlobalDeleteRole, attempt); err != nil {
		return err
	}
	if err := svc.existing(kind, slug); err != nil {
		return err
	}
	err := audit.InTx(ctx, svc.store, func(tx store.Store) error {
		role, err := tx.LockRole(ctx, kind, slug)
		if errors.Is(err, store.ErrNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		attempt.Target = roleTarget(role)
		if err := conditional.Check(etag, role.Etag); err != nil {
			return err
		}
		if err := managed.Check(ctx, role.ManagedBy); err != nil {
			return err
		}
		if err := rbac.RequireCoversRoleChange(ctx, tx, caller, kind, slug, role.Permissions); err != nil {
			return err
		}
		holders, err := tx.ListRoleHolders(ctx, kind, slug)
		if err != nil {
			return err
		}
		actor, object := audit.ActorFrom(caller), store.RoleBindingObject(kind)
		_, revoke := rolebinding.Actions(object)
		reason := "role " + slug + " deleted"
		for _, h := range holders {
			var id int64
			if h.ObjectID != nil {
				id = *h.ObjectID
			}
			if _, err := svc.audit.Record(ctx, tx, audit.Event{
				Action: revoke, Reason: reason, Actor: actor,
				Target:  rolebinding.AuditTarget(object, id, h.ObjectSlug),
				Subject: holderSubject(h),
				Details: map[string]any{"role": slug},
			}); err != nil {
				return err
			}
		}
		if err := tx.DeleteRoleBindingsOf(ctx, kind, slug); err != nil {
			return err
		}
		if err := tx.DeleteRole(ctx, role.ID); err != nil {
			return err
		}
		ev := audit.Event{Action: audit.RoleDelete, Actor: actor, Target: roleTarget(role), Details: map[string]any{"kind": kind}}
		if err := svc.audit.Change(ctx, tx, ev, project(role), nil); err != nil {
			return err
		}
		return svc.audit.Deleted(ctx, tx, audit.TargetRole, role.ID)
	})
	svc.refuseUncovered(ctx, err, attempt)
	return err
}

func (svc *service) Editable(ctx context.Context, caller model.Principal, kind string) (Editable, error) {
	if !slices.Contains(rbac.RoleKinds(), kind) {
		return Editable{}, ErrNotFound
	}
	global, err := rbac.GlobalPermissionsFor(ctx, svc.store, caller)
	if err != nil {
		return Editable{}, err
	}
	grant := rbac.GlobalGrant(kind)
	out := Editable{Kind: kind, Grant: Choice{Name: grant, Needs: grant, Allowed: slices.Contains(global, grant)}}
	for _, p := range rbac.Catalog[kind] {
		needs := rbac.GlobalProjection(kind, p.Name)
		out.Permissions = append(out.Permissions, Choice{
			Name: p.Name, Description: p.Description, Operations: slices.Clone(p.Operations), Needs: needs, Allowed: slices.Contains(global, needs),
		})
	}
	return out, nil
}

func holderSubject(h store.RoleHolder) *audit.Subject {
	if h.GroupID != nil {
		return &audit.Subject{Kind: audit.TargetGroup, ID: *h.GroupID, Name: deref(h.GroupSlug)}
	}
	return audit.SubjectOf(deref(h.UserKind), *h.UserID, deref(h.Username))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
