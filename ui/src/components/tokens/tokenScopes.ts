import type { ApiToken, ScopeKind, TokenScope } from '@/api/apitokens'

/** The expiry choices offered when a token is created; 90 days unless changed. */
export const EXPIRY_OPTIONS = [
    { value: '7', content: '7 days' },
    { value: '30', content: '30 days' },
    { value: '90', content: '90 days' },
    { value: '365', content: '1 year' },
    { value: 'never', content: 'Never' },
] as const

export const DEFAULT_EXPIRY = '90'

/** How soon an expiry is flagged in the list. */
export const EXPIRY_WARNING_DAYS = 14

/** The RFC 3339 expiry for a choice, or undefined for a token that never expires. */
export function expiryFor(choice: string, now = Date.now()): string | undefined {
    const days = Number(choice)
    if (!Number.isFinite(days) || days <= 0) {
        return undefined
    }
    return new Date(now + days * 24 * 60 * 60 * 1000).toISOString()
}

const KIND_NOUN: Record<ScopeKind, { one: string; all: string }> = {
    global: { one: 'global', all: 'global' },
    source: { one: 'source', all: 'all sources' },
    connection: { one: 'connection', all: 'all connections' },
    service_account: { one: 'service account', all: 'all service accounts' },
}

/** One scope in words: "source nginx: read, use", "all sources: read". */
export function describeScope(scope: TokenScope): string {
    const noun = KIND_NOUN[scope.kind]
    const target = scope.kind === 'global' ? noun.one : scope.object ? `${noun.one} ${scope.object.name}` : noun.all
    return `${target}: ${scope.permissions.join(', ')}`
}

/** A token's reach in a few words, for a table cell. */
export function describeAccess(token: Pick<ApiToken, 'mode' | 'scopes'>): string {
    if (token.mode === 'full') {
        return 'Full access'
    }
    if (token.scopes.length === 0) {
        return 'No access'
    }
    return token.scopes.length === 1 ? describeScope(token.scopes[0]) : `${token.scopes.length} scopes`
}
