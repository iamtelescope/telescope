import { describe, expect, it } from 'vitest'

import { oneByOne, partial } from './batch'
import { emptyValidation, type UIResponse } from './http'

const ok: UIResponse<unknown> = { result: true, errors: [], messages: [], validation: emptyValidation }
const refused: UIResponse<unknown> = { result: false, errors: ['no'], messages: [], validation: emptyValidation }
const declined: UIResponse<unknown> = { ...refused, errors: [], aborted: true }
const invalid: UIResponse<unknown> = { ...ok, validation: { ...emptyValidation, result: false } }

describe('oneByOne', () => {
    it('sends every item when each goes through', async () => {
        const sent: string[] = []
        const batch = await oneByOne(['a', 'b', 'c'], async (item) => {
            sent.push(item)
            return ok
        })
        expect(sent).toEqual(['a', 'b', 'c'])
        expect(batch).toMatchObject({ done: 3, total: 3, last: ok })
        expect(partial(batch)).toBe(false)
    })

    it.each([
        ['a refusal', refused],
        ['a declined change', declined],
        ['a failed validation', invalid],
    ])('stops at %s and counts what went before', async (_, stop) => {
        const sent: string[] = []
        const batch = await oneByOne(['a', 'b', 'c'], async (item) => {
            sent.push(item)
            return item === 'b' ? stop : ok
        })
        expect(sent).toEqual(['a', 'b'])
        expect(batch).toMatchObject({ done: 1, total: 3, last: stop })
        expect(partial(batch)).toBe(true)
    })

    it('is not partial when the first one stops it', async () => {
        const batch = await oneByOne(['a', 'b'], async () => declined)
        expect(batch.done).toBe(0)
        expect(partial(batch)).toBe(false)
    })
})
