import { describe, expect, it } from 'vitest'

import { createManagedGate, managerOf } from './managed'

describe('managerOf', () => {
    it('reads the manager of a refusal', () => {
        expect(managerOf({ managed: { manager: 'terraform' } })).toBe('terraform')
    })

    it('leaves other failures alone', () => {
        expect(managerOf(null)).toBeNull()
        expect(managerOf({ limit: { kind: 'system' } })).toBeNull()
        expect(managerOf({ managed: { manager: '' } })).toBeNull()
        expect(managerOf({ managed: 'terraform' })).toBeNull()
    })
})

describe('createManagedGate', () => {
    it('says no when nobody asks', async () => {
        expect(await createManagedGate().confirm('terraform')).toBe(false)
    })

    it('passes the answer of the person through', async () => {
        const gate = createManagedGate()
        const asked: string[] = []
        const stop = gate.subscribe(async (manager) => {
            asked.push(manager)
            return true
        })
        expect(await gate.confirm('terraform')).toBe(true)
        stop()
        expect(await gate.confirm('terraform')).toBe(false)
        expect(asked).toEqual(['terraform'])
    })
})
