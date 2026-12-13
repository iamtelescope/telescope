import { describe, expect, it } from 'vitest'

import { createSystemLimitGate, systemLimitOf, type SystemLimitRefusal } from './systemLimit'

const wire = {
    limit: {
        kind: 'system',
        name: '',
        counter: 'api_rate_per_user',
        limit: 3,
        period_ms: 3_600_000,
        retry_after_ms: 41_000,
    },
}
const message = 'API rate limit reached: 3 calls per 1 h per user. Retry in 41 s.'

describe('systemLimitOf', () => {
    it('reads a system refusal with the sentence of the server', () => {
        expect(systemLimitOf(wire, [message])).toEqual({
            counter: 'api_rate_per_user',
            limit: 3,
            period_ms: 3_600_000,
            retry_after_ms: 41_000,
            message,
        })
    })

    it('leaves a refusal by a connection or a source to its caller', () => {
        expect(systemLimitOf({ limit: { ...wire.limit, kind: 'source', name: 'nginx' } }, [message])).toBeNull()
    })

    it('is null for any other failure', () => {
        expect(systemLimitOf(undefined, ['boom'])).toBeNull()
        expect(systemLimitOf(null, [])).toBeNull()
        expect(systemLimitOf({ limit: null }, [])).toBeNull()
        expect(systemLimitOf({ items: [] }, [])).toBeNull()
    })
})

describe('system limit gate', () => {
    const refusal = systemLimitOf(wire, [message]) as SystemLimitRefusal

    it('shows one notice for a run of refusals, and a new one after it is dismissed', () => {
        const gate = createSystemLimitGate()
        const seen: SystemLimitRefusal[] = []
        gate.subscribe((r) => seen.push(r))

        gate.report(refusal)
        gate.report(refusal)
        gate.report(refusal)
        expect(seen).toHaveLength(1)

        gate.dismissed()
        gate.report(refusal)
        expect(seen).toHaveLength(2)
    })

    it('does not hold a notice back when nothing was there to show the first', () => {
        const gate = createSystemLimitGate()
        gate.report(refusal)
        const seen: SystemLimitRefusal[] = []
        gate.subscribe((r) => seen.push(r))
        gate.report(refusal)
        expect(seen).toHaveLength(1)
    })
})
