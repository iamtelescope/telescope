import { useEffect, useState } from 'react'

import { getSourceCollection, type CollectionStatus } from '@/api/sources'
import { useAbortableEffect } from '@/app/useAbortableEffect'

export interface SourceCollection {
    status: CollectionStatus | null
    /** Of the last request; an earlier `status` stays beside it. */
    error: string | null
    /** Asked again while `status` is on the screen. */
    refreshing: boolean
    reload: () => void
}

/**
 * What the collector did, for the Status and the Collector tab together: both
 * show the same contexts, so they share one answer. Nothing is asked until one
 * of them is `opened`.
 */
export function useSourceCollection(slug: string, opened: boolean): SourceCollection {
    const [status, setStatus] = useState<CollectionStatus | null>(null)
    const [error, setError] = useState<string | null>(null)
    const [loading, setLoading] = useState(false)
    const [generation, setGeneration] = useState(0)

    useEffect(() => {
        setStatus(null)
        setError(null)
        setLoading(false)
    }, [slug])

    useAbortableEffect(
        (signal) => {
            if (!opened) {
                return
            }
            setLoading(true)
            void getSourceCollection(slug, signal).then((response) => {
                if (response.aborted) {
                    return
                }
                setLoading(false)
                if (!response.result || !response.data) {
                    setError(response.errors[0] ?? 'The state of the collector could not be loaded.')
                    return
                }
                setError(null)
                setStatus(response.data)
            })
        },
        [slug, opened, generation],
    )

    return { status, error, refreshing: loading && status !== null, reload: () => setGeneration((n) => n + 1) }
}
