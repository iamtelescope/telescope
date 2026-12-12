import { useEffect, useRef, useState } from 'react'

import { fetchScopeStreams, type KubernetesPodParams } from '@/api/explorer'

/** Typing a filter should not fire a request per keystroke. */
const debounceMs = 300

export interface StreamsSummary {
    pods: number
    /** One apiserver request each -- this is what predicts the cost of a run. */
    streams: number
}

interface StreamsSummaryState {
    result: StreamsSummary | null
    loading: boolean
    error: string
}

/**
 * How much the current scope and pod filter resolve to, without the rows.
 *
 * Asks for a single row: the counts are computed over the whole match by a
 * separate query, so the page size only bounds what is transferred, and one
 * row is the smallest page the endpoint will serve.
 *
 * The last good answer is kept while a new one is in flight, and kept on error
 * too: a half-typed expression fails to parse on most keystrokes, and blanking
 * the label each time would make it flicker rather than inform.
 */
export function useStreamsSummary(slug: string, params: KubernetesPodParams, enabled: boolean): StreamsSummaryState {
    const [result, setResult] = useState<StreamsSummary | null>(null)
    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')

    const controller = useRef<AbortController | null>(null)
    // Serialised so the effect keys on the values rather than on a fresh object
    // rebuilt by the parent on every render.
    const key = JSON.stringify([slug, params, enabled])

    useEffect(() => {
        if (!enabled) {
            return
        }
        const timer = window.setTimeout(() => {
            controller.current?.abort()
            const ac = new AbortController()
            controller.current = ac
            setLoading(true)

            void fetchScopeStreams(slug, params, 0, 1, ac.signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                if (response.result && response.data) {
                    setResult({ pods: response.data.pods, streams: response.data.total })
                    setError('')
                    return
                }
                setError(response.errors[0] ?? 'Could not resolve the scope')
            })
        }, debounceMs)

        return () => window.clearTimeout(timer)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [key])

    return { result, loading, error }
}
