import type { ApiToken, CreateTokenInput } from './apitokens'
import type { SubjectKind } from './connections'
import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

// server/internal/web/handlers/serviceaccounts/dto.go:accountResponse.
export interface ServiceAccount {
    /** The account's identifier (its username): fixed at creation, in the slug format. */
    slug: string
    description: string
    is_active: boolean
    created_at: string
    /** Empty when the creator has since been deleted. */
    created_by: string
    token_count: number
    /** The most recent use of any of its tokens. */
    token_last_used_at: string | null
    /**
     * Whether an active person stands behind it: an active owner, a group with
     * an active member, or an active owning account that itself has one. Only
     * on a single account, never in the list -- it is worked out down the chain.
     */
    has_active_owner?: boolean
    /** How many people, groups and accounts own it; who they are is on the account's Access control tab. */
    owner_users: number
    owner_groups: number
    owner_accounts: number
    /** The caller's permissions on this account: read, edit, delete, grant, manage_tokens. */
    permissions: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export interface ServiceAccountRoleBinding {
    role: string
    user: { username: string; first_name: string; last_name: string; is_active: boolean } | null
    group: { slug: string; name: string } | null
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/** Something granted to the account itself. */
export interface ServiceAccountGrant {
    kind: 'global' | 'source' | 'connection' | 'group'
    /** Empty for global roles. */
    slug: string
    /** Empty for global roles. */
    name: string
    /** Empty for a group membership. */
    role: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export const canEditAccount = (a: { permissions: string[] }) => a.permissions.includes('edit')
export const canDeleteAccount = (a: { permissions: string[] }) => a.permissions.includes('delete')
export const canGrantAccount = (a: { permissions: string[] }) => a.permissions.includes('grant')
export const canManageTokens = (a: { permissions: string[] }) => a.permissions.includes('manage_tokens')

const BASE = '/ui/v1/service-accounts'
const one = (slug: string) => `${BASE}/${encodeURIComponent(slug)}`

/**
 * `sort` takes `name` (the slug), `created` or `last_used`; `q` matches the slug and
 * description; `mine` keeps only the accounts the caller holds a role on,
 * leaving out what a global permission alone shows.
 */
export function listServiceAccounts(
    params: ListParams & { mine?: 'true' },
    signal?: AbortSignal,
): Promise<UIResponse<Page<ServiceAccount>>> {
    return http.get<Page<ServiceAccount>>(withListParams(BASE, { ...params }), signal)
}

export function getServiceAccount(slug: string, signal?: AbortSignal): Promise<UIResponse<ServiceAccount>> {
    return http.get<ServiceAccount>(one(slug), signal)
}

export function createServiceAccount(input: {
    slug: string
    description: string
}): Promise<UIResponse<ServiceAccount>> {
    return http.post<ServiceAccount>(BASE, input)
}

export function updateServiceAccount(
    slug: string,
    patch: { description?: string; is_active?: boolean },
): Promise<UIResponse<ServiceAccount>> {
    return http.patch<ServiceAccount>(one(slug), patch)
}

export function deleteServiceAccount(slug: string): Promise<UIResponse<never>> {
    return http.del<never>(one(slug))
}

export function listServiceAccountRoleBindings(
    slug: string,
    params: ListParams & { subject: SubjectKind },
    signal?: AbortSignal,
): Promise<UIResponse<Page<ServiceAccountRoleBinding>>> {
    return http.get<Page<ServiceAccountRoleBinding>>(
        withListParams(`${one(slug)}/role-bindings`, { ...params }),
        signal,
    )
}

export function grantServiceAccountRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<never>> {
    return http.post<never>(`${one(slug)}/grant-role`, { subject, role })
}

export function revokeServiceAccountRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<never>> {
    return http.post<never>(`${one(slug)}/revoke-role`, { subject, role })
}

/** `sort` takes `kind`, `object` or `role`; `q` matches the object and the role. */
export function listServiceAccountGrants(
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<ServiceAccountGrant>>> {
    return http.get<Page<ServiceAccountGrant>>(withListParams(`${one(slug)}/grants`, { ...params }), signal)
}

export function listServiceAccountTokens(
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<ApiToken>>> {
    return http.get<Page<ApiToken>>(withListParams(`${one(slug)}/tokens`, { ...params }), signal)
}

export function createServiceAccountToken(slug: string, input: CreateTokenInput): Promise<UIResponse<ApiToken>> {
    return http.post<ApiToken>(`${one(slug)}/tokens`, input)
}

export function deleteServiceAccountTokens(slug: string, tokenSlugs: string[]): Promise<UIResponse<never>> {
    return http.post<never>(`${one(slug)}/tokens/delete`, { slugs: tokenSlugs })
}

/** What an action would strand, and what it would strand that the caller cannot see. */
export interface OrphanedAccounts {
    service_accounts: string[]
    hidden: number
}

/** The change whose effect on ownership is asked about. */
export type OwnershipChange =
    | { user: string }
    | { group: string }
    | { account: string; disable: true }
    | { account: string; owners: { kind: SubjectKind; name: string }[] }

/**
 * The service accounts that would be left with no active person behind them
 * if this user were deactivated, this group deleted, this account disabled or
 * these owners revoked -- for the warning in the confirmation of each.
 */
export function listOrphanedServiceAccounts(
    change: OwnershipChange,
    signal?: AbortSignal,
): Promise<UIResponse<OrphanedAccounts>> {
    let path: string
    if ('user' in change) {
        path = `/ui/v1/rbac/users/${encodeURIComponent(change.user)}/orphaned-service-accounts`
    } else if ('group' in change) {
        path = `/ui/v1/rbac/groups/${change.group}/orphaned-service-accounts`
    } else {
        const query = new URLSearchParams()
        if ('disable' in change) {
            query.set('disable', 'true')
        } else {
            change.owners.forEach((o) => query.append('owner', `${o.kind}:${o.name}`))
        }
        path = `${one(change.account)}/orphaned-service-accounts?${query}`
    }
    return http.get<OrphanedAccounts>(path, signal)
}
