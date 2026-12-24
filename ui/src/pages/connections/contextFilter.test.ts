import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { describe, expect, it } from 'vitest'

import type { MatchedContext } from '@/api/connections'
import {
    evaluateContextFilter,
    joinContextFilter,
    matchesSearch,
    splitContextFilter,
    toggleContext,
} from './contextFilter'

const shared = JSON.parse(
    readFileSync(fileURLToPath(new URL('../../../../tests-data/context-filter/cases.json', import.meta.url)), 'utf-8'),
) as {
    contexts: MatchedContext[]
    cases: { filter: string; matched: string[]; server_only?: boolean }[]
    invalid: string[]
}

function matched(filter: string): string[] {
    const outcome = evaluateContextFilter(filter, shared.contexts)
    return outcome.state === 'done' ? [...outcome.matched] : [outcome.state]
}

describe('evaluateContextFilter', () => {
    it.each(shared.cases)('agrees with the server on $filter', ({ filter, matched: expected, server_only }) => {
        expect(matched(filter)).toEqual(server_only ? ['server'] : expected)
    })

    it.each(shared.invalid)('takes %j for no filter', (filter) => {
        expect(evaluateContextFilter(filter, shared.contexts).state).toBe('invalid')
    })

    it('keeps everything without a filter', () => {
        expect(matched('')).toHaveLength(shared.contexts.length)
    })
})

describe('the picked contexts', () => {
    const none = { text: '', included: [], excluded: [] }

    it('narrows the text with the lists', () => {
        const one = toggleContext({ ...none, text: 'user = "admin" or name = "staging"' }, 'included', 'prod-eu')
        const two = toggleContext(one, 'included', 'staging')
        expect(joinContextFilter(two)).toBe('(user = "admin" or name = "staging") and name in ["prod-eu", "staging"]')
        expect(matched(joinContextFilter(two))).toEqual(['prod-eu', 'staging'])
        const three = toggleContext({ ...none, text: 'user = "admin" or name = "staging"' }, 'excluded', 'prod-us')
        expect(matched(joinContextFilter(three))).toEqual(['prod-eu', 'staging'])
    })

    it('takes a context out on the second pick, and moves it between the lists', () => {
        const picked = toggleContext(none, 'included', 'a')
        expect(toggleContext(picked, 'included', 'a')).toEqual(none)
        expect(toggleContext(picked, 'excluded', 'a')).toEqual({ ...none, excluded: ['a'] })
    })

    it.each([
        { ...none, included: ['a'] },
        { ...none, excluded: ['Dev "local"', 'x, "y"', 'back\\slash', 'a] and name not in ["b'] },
        { text: 'name ~ "^(a|b)$" or user', included: ['a', 'b'], excluded: ['c'] },
        { text: 'not (user = "x") and (cluster = "y")', included: [], excluded: ['c'] },
        { ...none, text: 'name = "a"' },
        none,
    ])('reads back what it wrote: $text $included $excluded', (parts) => {
        expect(splitContextFilter(joinContextFilter(parts))).toEqual(parts)
    })

    it.each([
        '(user = "a") or (user = "b") and name in ["c"]',
        'user = "a" and name in ["c"]',
        'name in ["a"] or user = "b"',
        'name in ["a"',
        '(name = "a")',
        'name in ["a"] and ',
    ])('leaves %s as text', (filter) => {
        expect(splitContextFilter(filter)).toEqual({ ...none, text: filter })
    })

    it('quotes the name', () => {
        expect(matched(joinContextFilter(toggleContext(none, 'included', 'Dev "local"')))).toEqual(['Dev "local"'])
    })
})

describe('matchesSearch', () => {
    it('wants every word, in any column and any case', () => {
        const row = ['prod-eu', 'eks-prod-eu', 'admin', 'payments']
        expect(matchesSearch(row, '')).toBe(true)
        expect(matchesSearch(row, 'EU  pay')).toBe(true)
        expect(matchesSearch(row, 'eu staging')).toBe(false)
        expect(matchesSearch(row, 'adminpayments'), 'a word does not span two columns').toBe(false)
    })
})
