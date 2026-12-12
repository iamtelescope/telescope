export interface GroupRef {
    slug: string
    name: string
}

// Wire shape of GET /ui/v1/auth/whoami. Deliberately limited to the fields the
// endpoint actually sends (server/internal/web/handlers/users/handler.go
// whoamiResponse) -- is_active and last_login belong to the RBAC users endpoint
// and would be permanently falsy if declared here.
export interface UserWire {
    username: string
    first_name?: string
    last_name?: string
    type?: string
    avatar_url?: string
    permissions?: string[]
    groups?: GroupRef[]
}

export interface User {
    username: string
    firstName: string
    lastName: string
    type: string
    avatarUrl: string
    permissions: string[]
    groups: GroupRef[]
}

export function isUserWire(value: unknown): value is UserWire {
    if (typeof value !== 'object' || value === null) {
        return false
    }
    const candidate = value as Partial<UserWire>
    return typeof candidate.username === 'string'
}

export function toUser(wire: UserWire): User {
    return {
        username: wire.username,
        firstName: wire.first_name ?? '',
        lastName: wire.last_name ?? '',
        type: wire.type ?? 'local',
        avatarUrl: wire.avatar_url ?? '',
        permissions: wire.permissions ?? [],
        groups: wire.groups ?? [],
    }
}

export function canReadUsers(user: User): boolean {
    return user.permissions.includes('global_read_user')
}

export function canCreateUser(user: User): boolean {
    return user.permissions.includes('global_create_user')
}

export function canEditUser(user: User): boolean {
    return user.permissions.includes('global_edit_user')
}

export function canResetUser(user: User): boolean {
    return user.permissions.includes('global_reset_user')
}

export function canReadGroups(user: User): boolean {
    return user.permissions.includes('global_read_group')
}

export function canCreateGroup(user: User): boolean {
    return user.permissions.includes('global_create_group')
}

export function canEditGroup(user: User): boolean {
    return user.permissions.includes('global_edit_group')
}

export function canDeleteGroup(user: User): boolean {
    return user.permissions.includes('global_delete_group')
}

export function canManageGroupMembers(user: User): boolean {
    return user.permissions.includes('global_manage_members_group')
}

export function canGrantGlobalRole(user: User): boolean {
    return user.permissions.includes('grant_global_role')
}

export function canReadRoles(user: User): boolean {
    return user.permissions.includes('global_read_role')
}

export function canCreateRole(user: User): boolean {
    return user.permissions.includes('global_create_role')
}

export function canEditRole(user: User): boolean {
    return user.permissions.includes('global_edit_role')
}

export function canDeleteRole(user: User): boolean {
    return user.permissions.includes('global_delete_role')
}

/** The global view_guardrail_usage permission: the query limit counters in use, across everything. */
export function canViewGuardrailUsage(user: User): boolean {
    return user.permissions.includes('view_guardrail_usage')
}

export function canManageSystemGuardrails(user: User): boolean {
    return user.permissions.includes('manage_system_guardrails')
}

export function canManageSystemSettings(user: User): boolean {
    return user.permissions.includes('manage_system_settings')
}

/** The system guardrails and their overrides: to those who change them and to view_guardrail_usage. */
export function canReadSystemGuardrails(user: User): boolean {
    return canManageSystemGuardrails(user) || canViewGuardrailUsage(user)
}

/** The Guardrails page has a tab for each of the three; any one of them opens it. */
export const GUARDRAILS_PAGE_PERMISSIONS = [
    'view_guardrail_usage',
    'manage_system_guardrails',
    'manage_system_settings',
]

export function canOpenGuardrailsPage(user: User): boolean {
    return GUARDRAILS_PAGE_PERMISSIONS.some((p) => user.permissions.includes(p))
}

export function canCreateSource(user: User): boolean {
    return user.permissions.includes('global_create_source')
}

export function canCreateConnection(user: User): boolean {
    return user.permissions.includes('global_create_connection')
}

/** The kubeconfig auth mode of a Kubernetes connection, as the server config sets it. */
export interface KubeconfigConfig {
    enabled: boolean
    allowed_paths: string[]
}

export interface AppConfig {
    show_docs_url: boolean
    show_github_url: boolean
    github_url: string
    docs_url: string
    kubeconfig: KubeconfigConfig
    /** The server runs in a Kubernetes pod with a ServiceAccount token: the in-cluster mode works. */
    in_cluster: boolean
    /** The server's maximum for an MCP log query; 0 when the server did not say. */
    mcp_logs: { max_rows: number; max_bytes: number }
    /**
     * `oauth_resource` is the address of the MCP endpoint as the server config
     * names it, and is empty when a client cannot sign in through the browser
     * (http.public_base_url is not set, or is not https and not loopback).
     */
    mcp: { enabled: boolean; oauth_resource: string }
}

export const defaultConfig: AppConfig = {
    show_docs_url: false,
    show_github_url: false,
    github_url: '',
    docs_url: '',
    kubeconfig: { enabled: false, allowed_paths: [] },
    in_cluster: false,
    mcp_logs: { max_rows: 0, max_bytes: 0 },
    mcp: { enabled: false, oauth_resource: '' },
}

// Only http(s) may reach window.open or an href. These URLs come from server
// config, so this is defence in depth rather than a live exploit -- but
// `noopener` does nothing against a `javascript:` target.
export function isSafeExternalUrl(url: string): boolean {
    try {
        const parsed = new URL(url, window.location.origin)
        return parsed.protocol === 'https:' || parsed.protocol === 'http:'
    } catch {
        return false
    }
}
