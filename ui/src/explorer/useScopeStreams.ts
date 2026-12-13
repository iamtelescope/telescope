import { useCallback, useEffect, useRef, useState } from 'react'

import { fetchScopeStreams, type KubernetesPodParams, type StreamRow } from '@/api/explorer'

/** Ticking through a few boxes should not fire a request per tick. */
const debounceMs = 300

/** Matches the server's own default; the pager can still ask for more. */
const defaultPageSize = 15

export interface ScopeStreamsState {
    items: StreamRow[]
    /** Streams in the WHOLE match, which is what sizes the pager. */
    total: number
    pods: number
    /**
     * A page has arrived at least once. Zero counts before that mean "not
     * asked yet", which reads identically to "nothing matches" unless the
     * caller can tell them apart.
     */
    loaded: boolean
    page: number
    pageSize: number
    loading: boolean
    error: string
    setPage: (page: number, pageSize: number) => void
}

/**
 * One page of the streams the current scope resolves to.
 *
 * Paged on the server rather than in the browser: a selection of a few whole
 * contexts names hundreds of thousands of streams, and unlike the counts, the
 * rows cannot be aggregated -- the individual pod names are the point.
 *
 * The previous page is kept while the next is in flight, so the table does not
 * blank between pages, and kept on error too.
 */
export function useScopeStreams(slug: string, params: KubernetesPodParams, enabled: boolean): ScopeStreamsState {
    const [items, setItems] = useState<StreamRow[]>([])
    const [total, setTotal] = useState(0)
    const [pods, setPods] = useState(0)
    const [page, setPageState] = useState(1)
    const [pageSize, setPageSize] = useState(defaultPageSize)
    const [loaded, setLoaded] = useState(false)
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')

    const controller = useRef<AbortController | null>(null)
    // Serialised so the effect keys on the values, not on an object the parent
    // rebuilds on every render.
    const key = JSON.stringify([slug, params])

    // A different selection is a different result set, so paging starts over --
    // page 40 of the previous one says nothing about this one.
    useEffect(() => {
        setPageState(1)
    }, [key])

    const setPage = useCallback((next: number, nextSize: number) => {
        setPageState(next)
        setPageSize(nextSize)
    }, [])

    useEffect(() => {
        if (!enabled) {
            return
        }
        const timer = window.setTimeout(() => {
            controller.current?.abort()
            const ac = new AbortController()
            controller.current = ac
            setLoading(true)

            void fetchScopeStreams(slug, params, (page - 1) * pageSize, pageSize, ac.signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                if (response.result && response.data) {
                    setItems(response.data.items)
                    setTotal(response.data.total)
                    setPods(response.data.pods)
                    setLoaded(true)
                    setError('')
                    return
                }
                setError(response.errors[0] ?? 'Could not resolve streams')
            })
        }, debounceMs)

        return () => window.clearTimeout(timer)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [key, page, pageSize, enabled])

    return { items, total, pods, loaded, page, pageSize, loading, error, setPage }
}
