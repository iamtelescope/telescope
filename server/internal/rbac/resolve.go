package rbac

import (
	"context"
	"log/slog"
	"slices"
	"sync"

	"github.com/iamtelescope/telescope/internal/store"
)

type RoleReader interface {
	ListRolesOfKind(ctx context.Context, kind string) ([]store.Role, error)
}

type roleBookKey struct{}

type roleBook struct {
	mu     sync.Mutex
	byKind map[string]map[string]Role
}

func WithRoleBook(ctx context.Context) context.Context {
	return context.WithValue(ctx, roleBookKey{}, &roleBook{byKind: map[string]map[string]Role{}})
}

func IsRolePermission(kind, perm string) bool {
	return slices.ContainsFunc(Catalog[kind], func(p Permission) bool { return p.Name == perm })
}

func RoleFromStore(r store.Role) Role {
	out := Role{Slug: r.Slug, Name: r.Name, Description: r.Description, Permissions: []string{}, ManagedBy: r.ManagedBy, Etag: r.Etag, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
	for _, p := range r.Permissions {
		if IsRolePermission(r.Kind, p) {
			out.Permissions = append(out.Permissions, p)
		} else {
			out.Unknown = append(out.Unknown, p)
		}
	}
	return out
}

func CustomRoles(ctx context.Context, s RoleReader, kind string) (map[string]Role, error) {
	book, _ := ctx.Value(roleBookKey{}).(*roleBook)
	if book != nil {
		book.mu.Lock()
		defer book.mu.Unlock()
		if roles, ok := book.byKind[kind]; ok {
			return roles, nil
		}
	}
	rows, err := s.ListRolesOfKind(ctx, kind)
	if err != nil {
		return nil, err
	}
	roles := make(map[string]Role, len(rows))
	for _, r := range rows {
		roles[r.Slug] = RoleFromStore(r)
	}
	if book != nil {
		book.byKind[kind] = roles
	}
	return roles, nil
}

func ResolveRole(ctx context.Context, s RoleReader, kind, slug string) (Role, bool, error) {
	if IsBuiltinRole(slug) {
		r, ok := Roles[kind][slug]
		return r, ok, nil
	}
	roles, err := CustomRoles(ctx, s, kind)
	if err != nil {
		return Role{}, false, err
	}
	r, ok := roles[slug]
	return r, ok, nil
}

func expandRole(ctx context.Context, s RoleReader, kind, slug string, perms map[string]struct{}) error {
	role, ok, err := ResolveRole(ctx, s, kind, slug)
	if err != nil {
		return err
	}
	if !ok {
		slog.Default().LogAttrs(ctx, slog.LevelWarn, "rbac: a role binding names a role this server does not know",
			slog.String("kind", kind), slog.String("role", slug))
		return nil
	}
	if len(role.Unknown) > 0 {
		slog.Default().LogAttrs(ctx, slog.LevelWarn, "rbac: a role carries permissions this server does not know; they give nothing",
			slog.String("kind", kind), slog.String("role", slug), slog.Any("permissions", role.Unknown))
	}
	for _, p := range role.Permissions {
		perms[p] = struct{}{}
	}
	return nil
}

func rolesGranting(ctx context.Context, s RoleReader, kind, perm string) ([]string, error) {
	out := []string{}
	for slug, role := range Roles[kind] {
		if slices.Contains(role.Permissions, perm) {
			out = append(out, slug)
		}
	}
	custom, err := CustomRoles(ctx, s, kind)
	if err != nil {
		return nil, err
	}
	for slug, role := range custom {
		if slices.Contains(role.Permissions, perm) {
			out = append(out, slug)
		}
	}
	slices.Sort(out)
	return out, nil
}
