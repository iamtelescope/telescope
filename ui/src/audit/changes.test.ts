import { describe, expect, it } from 'vitest'

import { displayValue, flattenChanges } from './changes'

describe('flattenChanges', () => {
    it('walks nested fields down to their old and new values', () => {
        expect(
            flattenChanges({
                name: { old: 'Prod', new: 'Production' },
                columns: { level: { type: { old: 'String', new: 'LowCardinality(String)' } } },
            }),
        ).toEqual([
            { path: 'name', old: 'Prod', new: 'Production' },
            { path: 'columns.level.type', old: 'String', new: 'LowCardinality(String)' },
        ])
    })

    it('keeps a field present on one side only', () => {
        expect(flattenChanges({ bypass_shared: { new: true }, timeout_ms: { old: 60000 } })).toEqual([
            { path: 'bypass_shared', new: true },
            { path: 'timeout_ms', old: 60000 },
        ])
    })

    it('says what is known about a secret instead of a value', () => {
        expect(
            flattenChanges({
                secrets: { password: { changed: true } },
                token: { new: { set: true } },
            }),
        ).toEqual([
            { path: 'secrets.password', note: 'secret changed' },
            { path: 'token', note: 'secret set' },
        ])
    })

    it('treats a whole object on one side as a value, not as more fields', () => {
        expect(flattenChanges({ data: { old: { host: 'a', port: 1 } } })).toEqual([
            { path: 'data', old: { host: 'a', port: 1 } },
        ])
    })

    it('reports a value too large to keep', () => {
        expect(flattenChanges({ query: { new: { truncated: true, size: 9000, sha256: 'x' } } })).toEqual([
            { path: 'query', note: 'too large to keep (9000 bytes)' },
        ])
    })

    it('has nothing to say about no changes', () => {
        expect(flattenChanges(null)).toEqual([])
        expect(flattenChanges({})).toEqual([])
    })
})

describe('displayValue', () => {
    it('shows strings as they are and the rest as JSON', () => {
        expect(displayValue('Prod')).toBe('Prod')
        expect(displayValue(60000)).toBe('60000')
        expect(displayValue(['read'])).toBe('["read"]')
        expect(displayValue(null)).toBe('null')
        expect(displayValue(undefined)).toBe('')
    })
})
