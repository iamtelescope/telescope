import { describe, expect, it } from 'vitest'

import {
    ANY,
    formatScopePath,
    formatScopePaths,
    isPathPartial,
    isPathSelected,
    parseScopePath,
    parseScopePaths,
    toggleScopePath,
    type ScopePath,
} from './scopePaths'

const path = (context: string, namespace: string, workload: string, container: string): ScopePath => ({
    context,
    namespace,
    workload,
    container,
})

describe('parseScopePath', () => {
    it('reads the four levels of a plain path', () => {
        expect(parseScopePath('prod:payments:api:app')).toEqual(path('prod', 'payments', 'api', 'app'))
    })

    /*
     * The reason the parser works right to left at all. A kubeconfig context is
     * frequently an ARN, and splitting left to right tears it into pieces that
     * silently address a different cluster -- nothing throws, the query just
     * runs somewhere else.
     */
    it('keeps a context that contains colons whole', () => {
        const parsed = parseScopePath('arn:aws:eks:eu-west-1:123456789012:cluster/prod:payments:api:app')
        expect(parsed).toEqual(path('arn:aws:eks:eu-west-1:123456789012:cluster/prod', 'payments', 'api', 'app'))
    })

    it('reads a path whose lower levels are open', () => {
        expect(parseScopePath('prod:*:*:*')).toEqual(path('prod', ANY, ANY, ANY))
    })

    // Fewer than four parts cannot be assigned to levels without guessing, and
    // a guess here silently changes what a saved view queries.
    it('rejects anything that is not four parts', () => {
        expect(parseScopePath('prod:payments:api')).toBeNull()
        expect(parseScopePath('prod')).toBeNull()
        expect(parseScopePath('')).toBeNull()
    })

    it('round-trips through formatting', () => {
        const token = 'arn:aws:eks:eu-west-1:1:cluster/prod:kube-system:coredns:coredns'
        expect(formatScopePath(parseScopePath(token) as ScopePath)).toBe(token)
    })
})

describe('parseScopePaths', () => {
    it('takes both a comma-joined string and a list', () => {
        const expected = [path('a', ANY, ANY, ANY), path('b', 'ns', ANY, ANY)]
        expect(parseScopePaths('a:*:*:*,b:ns:*:*')).toEqual(expected)
        expect(parseScopePaths(['a:*:*:*', 'b:ns:*:*'])).toEqual(expected)
    })

    it('is empty for nothing at all', () => {
        expect(parseScopePaths(undefined)).toEqual([])
        expect(parseScopePaths('')).toEqual([])
    })

    // A malformed token is dropped rather than poisoning the whole selection:
    // one bad entry in a hand-edited URL should not empty the scope.
    it('drops tokens it cannot read and keeps the rest', () => {
        expect(parseScopePaths('a:*:*:*,broken,b:ns:*:*')).toEqual([
            path('a', ANY, ANY, ANY),
            path('b', 'ns', ANY, ANY),
        ])
    })
})

describe('toggleScopePath', () => {
    it('adds a path that is not selected', () => {
        const next = toggleScopePath([], path('prod', ANY, ANY, ANY))
        expect(formatScopePaths(next)).toBe('prod:*:*:*')
    })

    it('removes the same path again', () => {
        const selected = [path('prod', ANY, ANY, ANY)]
        expect(toggleScopePath(selected, path('prod', ANY, ANY, ANY))).toEqual([])
    })

    /*
     * Ticking a level has to mean that level. Keeping the narrower paths would
     * leave the broader choice doing nothing at all -- the reader ticks "the
     * whole namespace" and still gets only the two workloads they had picked.
     */
    it('replaces what it subsumes', () => {
        const selected = [path('prod', 'payments', 'api', ANY), path('prod', 'payments', 'worker', ANY)]
        const next = toggleScopePath(selected, path('prod', 'payments', ANY, ANY))
        expect(formatScopePaths(next)).toBe('prod:payments:*:*')
    })

    it('leaves a different branch alone', () => {
        const selected = [path('staging', 'payments', ANY, ANY)]
        const next = toggleScopePath(selected, path('prod', 'payments', ANY, ANY))
        expect(formatScopePaths(next)).toBe('staging:payments:*:*,prod:payments:*:*')
    })
})

describe('isPathSelected / isPathPartial', () => {
    const selected = [path('prod', 'payments', 'api', ANY)]

    it('reports the exact path as selected', () => {
        expect(isPathSelected(selected, path('prod', 'payments', 'api', ANY))).toBe(true)
        expect(isPathSelected(selected, path('prod', 'payments', ANY, ANY))).toBe(false)
    })

    // The indeterminate checkbox: something under this level is chosen, but not
    // the level itself.
    it('reports an ancestor as partial', () => {
        expect(isPathPartial(selected, path('prod', 'payments', ANY, ANY))).toBe(true)
        expect(isPathPartial(selected, path('prod', ANY, ANY, ANY))).toBe(true)
    })

    it('does not report the selected path itself as partial', () => {
        expect(isPathPartial(selected, path('prod', 'payments', 'api', ANY))).toBe(false)
    })

    it('does not report an unrelated branch as partial', () => {
        expect(isPathPartial(selected, path('staging', ANY, ANY, ANY))).toBe(false)
    })
})
