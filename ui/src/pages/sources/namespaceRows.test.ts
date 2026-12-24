import { describe, expect, it } from 'vitest'

import { searchNamespaces } from './namespaceRows'

const rows = [
    { context: 'prod-eu', namespaces: ['checkout', 'payments'] },
    { context: 'staging', namespaces: ['payments'] },
    { context: 'broken', namespaces: [], error: 'connection refused' },
]

describe('searchNamespaces', () => {
    it('keeps everything without a search', () => {
        expect(searchNamespaces(rows, '  ')).toEqual(rows)
    })

    it('keeps the namespaces that match, under their context', () => {
        expect(searchNamespaces(rows, 'PAY')).toEqual([
            { context: 'prod-eu', namespaces: ['payments'] },
            { context: 'staging', namespaces: ['payments'] },
        ])
        expect(searchNamespaces(rows, 'prod check')).toEqual([{ context: 'prod-eu', namespaces: ['checkout'] }])
    })

    it('keeps a whole context that matches, also a failed one', () => {
        expect(searchNamespaces(rows, 'prod')).toEqual([rows[0]])
        expect(searchNamespaces(rows, 'refused')).toEqual([rows[2]])
    })
})
