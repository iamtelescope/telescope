import { useState } from 'react'

import type { FacetColumnResult } from '@/api/explorer'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import type { FacetRef, FacetSearchMode } from './facets'

export interface FacetValuesRequest extends FacetRef {
    limit: number
    search: string
    narrow: string
}

export type FacetValuesAnswer = { aborted: true } | { aborted: false; facet: FacetColumnResult | null; error: string }

/** The run the facets on screen are of, and how to read more values of one of them under it. */
export interface FacetValuesSource {
    run: number
    /** The selection the counts on screen are narrowed by. */
    narrow: string
    /** How a search is matched with a value. */
    mode: FacetSearchMode
    load: (request: FacetValuesRequest, signal: AbortSignal) => Promise<FacetValuesAnswer>
}

interface Stored {
    run: number
    limit: number
    search: string
    mode: FacetSearchMode
    facet: FacetColumnResult
}

interface FacetValuesOptions {
    source: FacetValuesSource
    facetRef: FacetRef
    /** 0: nothing to read. */
    limit: number
    search: string
    enabled: boolean
    delay?: number
}

const wait = (ms: number) => new Promise<void>((resolve) => window.setTimeout(resolve, ms))

/**
 * The values of one facet past those that came with the run, under the
 * selection that the run was counted with.
 */
export function useFacetValues({ source, facetRef, limit, search, enabled, delay = 0 }: FacetValuesOptions) {
    const { run, narrow, mode, load } = source
    const [stored, setStored] = useState<Stored | null>(null)
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')
    const [attempt, setAttempt] = useState(0)

    const sameSearch = stored?.search === search && (search === '' || stored.mode === mode)
    const current = stored?.run === run && sameSearch ? stored : null

    useAbortableEffect(
        (signal) => {
            setLoading(false)
            setError('')
            if (limit === 0 || !enabled) {
                return
            }
            if (current?.limit === limit) {
                return
            }
            setLoading(true)
            const read = async () => {
                if (delay > 0 && !current) {
                    await wait(delay)
                    if (signal.aborted) {
                        return
                    }
                }
                const answer = await load({ ...facetRef, limit, search, narrow }, signal)
                if (answer.aborted || signal.aborted) {
                    return
                }
                setLoading(false)
                if (answer.error) {
                    setError(answer.error)
                    return
                }
                const facet = answer.facet ?? {
                    name: facetRef.column,
                    key: facetRef.key,
                    values: [],
                    other: 0,
                    truncated: false,
                }
                setStored({ run, limit, search, mode, facet })
            }
            void read()
        },
        [run, narrow, limit, search, mode, enabled, attempt],
    )

    return {
        /** Of this run and this search; until the answer lands, with the limit before. */
        facet: current?.facet ?? null,
        loading,
        error,
        retry: () => setAttempt((n) => n + 1),
    }
}
