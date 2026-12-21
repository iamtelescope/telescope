import type { ScopeKind, TokenScope } from './apitokens'
import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

/**
 * The sets of permissions a user can give a client. An MCP client takes explore or manage; telescopectl takes
 * explore or full (every permission of the user). The server builds the scopes from the name.
 */
export type GrantSet = 'explore' | 'manage' | 'full'

// server/internal/web/handlers/oauth/consent.go:permissionResponse.
export interface ConsentPermission {
    kind: ScopeKind
    name: string
    description: string
    /** SQL as the connection's account: shown with a warning. */
    dangerous: boolean
    /** Not part of the set unless asked for -- `raw_query`. */
    optional: boolean
    /** In the set, but the user does not hold it, so the connection will not either. */
    missing: boolean
}

export interface ConsentSet {
    name: GrantSet
    /** The set is given only until a time. */
    needs_until: boolean
    /** The set can be narrowed to chosen sources. */
    picks_sources: boolean
    permissions: ConsentPermission[]
}

// server/internal/web/handlers/oauth/consent.go:consentResponse.
export interface Consent {
    request: {
        id: string
        client_id: string
        client_name: string
        /** The built-in client: any program on the user's machine, which Telescope cannot tell apart. */
        builtin: boolean
        /** telescopectl, the command-line client of Telescope. */
        cli: boolean
        /** The name telescopectl offers for its sign-in; empty for any other client. */
        name_hint: string
        redirect_uri: string
        expires_at: string
    }
    sets: ConsentSet[]
    manage_default_ttl_seconds: number
    manage_max_ttl_seconds: number
}

export interface GrantInput {
    /** The name of the connection. Empty at the consent means the name of the client. */
    name?: string
    set: GrantSet
    raw_query: boolean
    /** Source slugs; empty for every source. */
    sources: string[]
    /** RFC 3339; omitted for access with no end. */
    until?: string
}

/** Where to send the browser once the request is decided: the client's own address, with a code or an error. */
export interface Decision {
    redirect: string
}

// server/internal/web/handlers/oauth/consent.go:connectionResponse. No secret
// and no prefix of one: a connection's tokens are the client's, not the user's.
export interface McpConnection {
    slug: string
    name: string
    client_id: string
    builtin: boolean
    /** A sign-in of telescopectl. */
    cli: boolean
    set: GrantSet
    scopes: TokenScope[]
    created_at: string
    last_used_at: string | null
    /** The "access until" chosen at the consent; a refresh never moves it. */
    expires_at: string | null
    /** When the connection ends if the client does not use it. */
    refresh_expires_at: string | null
}

// server/internal/web/handlers/oauth/consent.go:connectionFormResponse: one
// connection and what its owner may give it now.
export interface McpConnectionForm {
    connection: McpConnection
    sets: ConsentSet[]
    manage_default_ttl_seconds: number
    manage_max_ttl_seconds: number
}

const BASE = '/ui/v1/oauth'

export function getConsent(requestId: string, signal?: AbortSignal): Promise<UIResponse<Consent>> {
    return http.get<Consent>(`${BASE}/requests/${encodeURIComponent(requestId)}`, signal)
}

export function approveConsent(requestId: string, grant: GrantInput): Promise<UIResponse<Decision>> {
    return http.post<Decision>(`${BASE}/requests/${encodeURIComponent(requestId)}/approve`, grant)
}

export function denyConsent(requestId: string): Promise<UIResponse<Decision>> {
    return http.post<Decision>(`${BASE}/requests/${encodeURIComponent(requestId)}/deny`)
}

/** `sort` takes `name` or `created` (the default, newest first when `desc`); `q` matches the name and the slug. */
export function listMcpConnections(params: ListParams, signal?: AbortSignal): Promise<UIResponse<Page<McpConnection>>> {
    return http.get<Page<McpConnection>>(withListParams(`${BASE}/connections`, { ...params }), signal)
}

export function revokeMcpConnection(slug: string): Promise<UIResponse<never>> {
    return http.del<never>(`${BASE}/connections/${encodeURIComponent(slug)}`)
}

export function getMcpConnection(slug: string, signal?: AbortSignal): Promise<UIResponse<McpConnectionForm>> {
    return http.get<McpConnectionForm>(`${BASE}/connections/${encodeURIComponent(slug)}`, signal)
}

/** The whole form, as at the consent: the connection takes these permissions at once and keeps its tokens. */
export function updateMcpConnection(slug: string, grant: GrantInput): Promise<UIResponse<never>> {
    return http.patch<never>(`${BASE}/connections/${encodeURIComponent(slug)}`, grant)
}

// server/internal/web/handlers/oauth/device.go:deviceConsentResponse: a sign-in of
// telescopectl started on another device, found by the code the person typed.
export interface DeviceConsent extends Consent {
    /** The address the sign-in was started from, as the server saw it. */
    client_addr: string
    requested_at: string
    /** The longest a sign-in with a code lives; a refresh does not move its end. */
    max_ttl_seconds: number
}

/** Finds the sign-in a code belongs to. A wrong, used or expired code is a validation error on `user_code`. */
export function lookupDeviceCode(userCode: string): Promise<UIResponse<DeviceConsent>> {
    return http.post<DeviceConsent>(`${BASE}/device/lookup`, { user_code: userCode })
}

export function approveDevice(requestId: string, grant: GrantInput): Promise<UIResponse<never>> {
    return http.post<never>(`${BASE}/device/${encodeURIComponent(requestId)}/approve`, grant)
}

export function denyDevice(requestId: string): Promise<UIResponse<never>> {
    return http.post<never>(`${BASE}/device/${encodeURIComponent(requestId)}/deny`)
}
