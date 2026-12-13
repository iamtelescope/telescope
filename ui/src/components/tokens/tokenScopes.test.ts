import { describe, expect, it } from 'vitest'

import { describeAccess, describeScope, expiryFor } from './tokenScopes'

describe('expiryFor', () => {
    const now = Date.UTC(2026, 0, 1)

    it('adds the chosen number of days', () => {
        expect(expiryFor('90', now)).toBe('2026-04-01T00:00:00.000Z')
    })

    it('leaves out the expiry for a token that never expires', () => {
        expect(expiryFor('never', now)).toBeUndefined()
    })
})

describe('describeScope', () => {
    it('names the object when there is one', () => {
        expect(
            describeScope({ kind: 'source', object: { slug: 'nginx', name: 'Nginx' }, permissions: ['read', 'use'] }),
        ).toBe('source Nginx: read, use')
    })

    it('says "all" for a scope over every object of a kind', () => {
        expect(describeScope({ kind: 'connection', object: null, permissions: ['read'] })).toBe('all connections: read')
        expect(describeScope({ kind: 'service_account', object: null, permissions: ['manage_tokens'] })).toBe(
            'all service accounts: manage_tokens',
        )
    })

    it('names a service account', () => {
        expect(
            describeScope({ kind: 'service_account', object: { slug: 'ci', name: 'ci' }, permissions: ['read'] }),
        ).toBe('service account ci: read')
    })

    it('reads a global scope as global', () => {
        expect(describeScope({ kind: 'global', object: null, permissions: ['global_create_source'] })).toBe(
            'global: global_create_source',
        )
    })
})

describe('describeAccess', () => {
    it('reads full and empty scoped tokens plainly', () => {
        expect(describeAccess({ mode: 'full', scopes: [] })).toBe('Full access')
        expect(describeAccess({ mode: 'scoped', scopes: [] })).toBe('No access')
    })

    it('counts several scopes rather than listing them', () => {
        const scope = { kind: 'source' as const, object: null, permissions: ['read'] }
        expect(describeAccess({ mode: 'scoped', scopes: [scope, scope] })).toBe('2 scopes')
    })
})
