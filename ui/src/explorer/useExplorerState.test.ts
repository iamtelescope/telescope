import { describe, expect, it } from 'vitest'

import type { SavedView } from '@/api/savedViews'
import type { Source } from '@/api/sources'

import { rawQueryFromLink, toRequestContextColumns } from './useExplorerState'

describe('toRequestContextColumns', () => {
    /*
     * The bug this exists to prevent, which we have already shipped once: a
     * multi-value column left out of the set travels as a single string, the
     * server's list decoder takes nothing from it, and the filter quietly stops
     * narrowing anything. Nothing errors; the results are just wrong.
     */
    it('sends the multi-value columns as lists', () => {
        expect(toRequestContextColumns({ scope: 'a:*:*:*,b:ns:*:*' })).toEqual({
            scope: ['a:*:*:*', 'b:ns:*:*'],
        })
        expect(toRequestContextColumns({ container: 'api,worker' })).toEqual({
            container: ['api', 'worker'],
        })
    })

    it('reads a scope field by its own rules, also one named like a container', () => {
        const source = { scope: [{ column: 'container' }] } as unknown as Source
        expect(toRequestContextColumns({ container: 'a\\,b,c' }, source)).toEqual({ container: ['a,b', 'c'] })
    })

    it('sends everything else as the string it is', () => {
        expect(toRequestContextColumns({ containers_flyql_filter: 'container != "istio-proxy"' })).toEqual({
            containers_flyql_filter: 'container != "istio-proxy"',
        })
    })

    // An empty column is absent rather than empty: the server reads "no
    // restriction" from a missing key, and an empty list from an empty string
    // would be indistinguishable from "match nothing".
    it('omits empty values entirely', () => {
        expect(toRequestContextColumns({ scope: '', containers_flyql_filter: '' })).toEqual({})
    })

    it('drops the gaps a trailing or doubled comma leaves', () => {
        expect(toRequestContextColumns({ scope: 'a:*:*:*,,b:*:*:*,' })).toEqual({
            scope: ['a:*:*:*', 'b:*:*:*'],
        })
    })
})

describe('rawQueryFromLink', () => {
    const view = (raw_query?: string) => ({ data: { raw_query } }) as SavedView

    // A link carrying raw SQL may come from someone else, so it holds the
    // auto-run; anything without SQL in it must still run on open.
    it('holds for raw SQL in the URL', () => {
        expect(rawQueryFromLink(new URLSearchParams('raw_query=1%3D1'))).toBe(true)
        expect(rawQueryFromLink(new URLSearchParams('from=now-5m&raw_query=level%3D%27error%27'))).toBe(true)
    })

    // A shared view is someone else's SQL just the same.
    it('holds for raw SQL in the view being opened', () => {
        expect(rawQueryFromLink(new URLSearchParams('view=v'), view('1=1'))).toBe(true)
    })

    it('does not hold without it', () => {
        expect(rawQueryFromLink(new URLSearchParams(''))).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('query=level%3Derror'))).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('raw_query='))).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('raw_query=%20%20'))).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('view=v'), view())).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('view=v'), view(''))).toBe(false)
    })

    // Same precedence as readState: a URL value, even an empty one, replaces
    // the view's, so the editor and the hold always agree.
    it('lets the URL override the view', () => {
        expect(rawQueryFromLink(new URLSearchParams('raw_query='), view('1=1'))).toBe(false)
        expect(rawQueryFromLink(new URLSearchParams('raw_query=1%3D1'), view(''))).toBe(true)
    })
})
