import { describe, expect, it } from 'vitest'

import { followHttps } from './defaultPort'

const plain = { host: 'localhost', port: 8123, ssl: false }

describe('the port of a new ClickHouse connection', () => {
    it('follows the HTTPS switch while nobody typed a port', () => {
        const on = followHttps('clickhouse', false, false, plain, { ...plain, ssl: true })
        expect(on.port).toBe(8443)
        const off = followHttps('clickhouse', false, false, on, { ...on, ssl: false })
        expect(off.port).toBe(8123)
    })

    it('stays when the port was typed, also when it was typed as the default', () => {
        expect(followHttps('clickhouse', false, true, plain, { ...plain, ssl: true }).port).toBe(8123)
        const own = { ...plain, port: 9000 }
        expect(followHttps('clickhouse', false, true, own, { ...own, ssl: true }).port).toBe(9000)
    })

    it('stays on a stored connection', () => {
        expect(followHttps('clickhouse', true, false, plain, { ...plain, ssl: true }).port).toBe(8123)
    })

    it('stays for StarRocks, which has one port', () => {
        const sr = { ...plain, port: 9030 }
        expect(followHttps('starrocks', false, false, sr, { ...sr, ssl: true }).port).toBe(9030)
    })

    it('leaves every other change alone', () => {
        const next = { ...plain, host: 'ch.internal' }
        expect(followHttps('clickhouse', false, false, plain, next)).toBe(next)
    })
})
