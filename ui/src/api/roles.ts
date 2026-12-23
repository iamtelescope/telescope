import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

// server/internal/web/handlers/rbac/roles.go and the grantable-roles endpoints.

export type RoleKind = 'global' | 'source' | 'connection' | 'service_account'

export const ROLE_KINDS: { value: RoleKind; content: string }[] = [
    { value: 'global', content: 'Global' },
    { value: 'source', content: 'Source' },
    { value: 'connection', content: 'Connection' },
    { value: 'service_account', content: 'Service account' },
]

export const roleKindLabel = (kind: string) => ROLE_KINDS.find((k) => k.value === kind)?.content ?? kind

export interface Role {
    /** The role's address within its kind, fixed at creation. Built-in roles start with `tlsc-`. */
    slug: string
    name: string
    description: string
    builtin: boolean
    type: RoleKind
    permissions: string[]
    /** Bindings of the role on every object of its kind. */
    binding_count: number
    /** Null for a built-in role. */
    created_at: string | null
    updated_at: string | null
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/** `sort` takes `type`, `name`, `slug` or `binding_count`; `q` matches the name and the slug. */
export function listRoles(
    params: ListParams & { kind?: RoleKind },
    signal?: AbortSignal,
): Promise<UIResponse<Page<Role>>> {
    return http.get<Page<Role>>(withListParams('/ui/v1/rbac/roles', { ...params }), signal)
}

const rolePath = (kind: string, slug: string) =>
    `/ui/v1/rbac/roles/${encodeURIComponent(kind)}/${encodeURIComponent(slug)}`

export const roleHref = (kind: string, slug: string) =>
    `/rbac/roles/${encodeURIComponent(kind)}/${encodeURIComponent(slug)}`

export function getRole(kind: string, slug: string, signal?: AbortSignal): Promise<UIResponse<Role>> {
    return http.get<Role>(rolePath(kind, slug), signal)
}

export interface RoleInput {
    kind: RoleKind
    slug: string
    name: string
    description: string
    permissions: string[]
}

export function createRole(input: RoleInput): Promise<UIResponse<Role>> {
    return http.post<Role>('/ui/v1/rbac/roles', input)
}

/** The permissions are sent whole and replace the role's; every holder gets the change at once. */
export function updateRole(
    kind: string,
    slug: string,
    patch: { name?: string; description?: string; permissions?: string[] },
): Promise<UIResponse<Role>> {
    return http.patch<Role>(rolePath(kind, slug), patch)
}

/** Deletes the role and every binding of it. */
export function deleteRole(kind: string, slug: string): Promise<UIResponse<never>> {
    return http.del<never>(rolePath(kind, slug))
}

/** One permission of the form: whether this caller may put it in a role of the kind, and what that takes. */
export interface PermissionChoice {
    name: string
    description: string
    /** Each operation the permission allows: the same reference the documentation is built from. */
    operations: string[]
    /** The global permission the caller needs to include it (or to change a role of the kind at all). */
    needs: string
    allowed: boolean
}

export interface RolePermissions {
    type: RoleKind
    /** Grant on every object of the kind: without it no role of the kind can be made or changed. */
    grant: PermissionChoice
    permissions: PermissionChoice[]
}

export function getRolePermissions(kind: string, signal?: AbortSignal): Promise<UIResponse<RolePermissions>> {
    return http.get<RolePermissions>(`/ui/v1/rbac/role-permissions/${encodeURIComponent(kind)}`, signal)
}

/** A role the caller may or may not grant on one object; `missing` is what they lack there. */
export interface GrantableRole {
    slug: string
    name: string
    description: string
    builtin: boolean
    permissions: string[]
    allowed: boolean
    missing: string[]
}

const grantablePaths: Record<RoleKind, (slug: string) => string> = {
    global: () => '/ui/v1/rbac/grantable-roles',
    source: (slug) => `/ui/v1/sources/${encodeURIComponent(slug)}/grantable-roles`,
    connection: (slug) => `/ui/v1/connections/${encodeURIComponent(slug)}/grantable-roles`,
    service_account: (slug) => `/ui/v1/service-accounts/${encodeURIComponent(slug)}/grantable-roles`,
}

/** The roles of `kind` and whether the caller may grant each on the object named `slug` (ignored for global). */
export function listGrantableRoles(
    kind: RoleKind,
    slug: string,
    signal?: AbortSignal,
): Promise<UIResponse<GrantableRole[]>> {
    return http.get<GrantableRole[]>(grantablePaths[kind](slug), signal)
}
