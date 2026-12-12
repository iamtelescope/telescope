import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

export type TokenMode = 'full' | 'scoped'

/** What a scope applies to: global permissions, or sources / connections. */
export type ScopeKind = 'global' | 'source' | 'connection' | 'service_account'

export interface TokenScope {
    kind: ScopeKind
    /** The source, connection or service account; null for a global scope and for "every object of this kind". */
    object: { slug: string; name: string } | null
    permissions: string[]
}

// server/internal/web/handlers/apitokens/dto.go:TokenResponse.
// `token` holds the raw secret ONLY in the create response -- the server stores
// a hash, so the list endpoint can never return it again. `prefix` is what a
// list shows to tell tokens apart.
export interface ApiToken {
    /** Unique among the owner's tokens; fixed at creation. */
    slug: string
    name: string
    created: string
    prefix: string
    mode: TokenMode
    expires_at: string | null
    last_used_at: string | null
    scopes: TokenScope[]
    token?: string
}

/** A scope as the create request sends it: the object by slug, '' for every object of the kind. */
export interface ScopeInput {
    kind: ScopeKind
    object: string
    permissions: string[]
}

export interface CreateTokenInput {
    /** Empty asks the server to build one from the name. */
    slug: string
    name: string
    mode: TokenMode
    /** RFC 3339; omitted for a token that never expires. */
    expires_at?: string
    scopes: ScopeInput[]
}

export interface PermissionInfo {
    name: string
    description: string
}

/** The permissions a token can be scoped to, per kind. */
export type PermissionCatalog = Record<ScopeKind, PermissionInfo[]>

const BASE = '/ui/v1/auth/api-tokens'

/** `sort` takes `name`, `slug` or `created` (the default, newest first when `desc`); `q` matches the name and the slug. */
export function listTokens(params: ListParams, signal?: AbortSignal): Promise<UIResponse<Page<ApiToken>>> {
    return http.get<Page<ApiToken>>(withListParams(BASE, { ...params }), signal)
}

export function createToken(input: CreateTokenInput, signal?: AbortSignal): Promise<UIResponse<ApiToken>> {
    return http.post<ApiToken>(BASE, input, signal)
}

// Deletion is a POST with a body, not a DELETE -- see the handler.
export function deleteTokens(slugs: string[], signal?: AbortSignal): Promise<UIResponse<never>> {
    return http.post<never>(`${BASE}/delete`, { slugs }, signal)
}

export function getPermissionCatalog(signal?: AbortSignal): Promise<UIResponse<PermissionCatalog>> {
    return http.get<PermissionCatalog>(`${BASE}/permissions`, signal)
}

/** Whether a token's expiry has passed, or will within `days`. */
export function expiresWithin(token: Pick<ApiToken, 'expires_at'>, days: number, now = Date.now()): boolean {
    if (!token.expires_at) {
        return false
    }
    return new Date(token.expires_at).getTime() - now <= days * 24 * 60 * 60 * 1000
}

export function isExpired(token: Pick<ApiToken, 'expires_at'>, now = Date.now()): boolean {
    return token.expires_at !== null && new Date(token.expires_at).getTime() <= now
}
