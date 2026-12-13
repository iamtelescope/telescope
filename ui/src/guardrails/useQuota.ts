import { useCallback, useEffect, useRef, useState } from 'react'

import { getQuota, type Quota } from '@/api/guardrails'

const POLL_MS = 15_000
const EAGER_GAP_MS = 2_000

/**
 * The caller's limits on one source: read when the source opens, after each
 * query (`refresh`), when the reader points at or clicks the indicator
 * (`peek`), and every 15 s while the browser tab is visible, so a rate
 * allowance coming back shows without a run. Reading the quota is a
 * Postgres read, never a query to the source, and spends no limit. A failed
 * read keeps the last answer rather than blanking the indicator.
 */
export function useQuota(slug: string): { quota: Quota | null; refresh: () => void; peek: () => void } {
    const [quota, setQuota] = useState<Quota | null>(null)
    const controller = useRef<AbortController | null>(null)
    const lastRead = useRef(0)

    const refresh = useCallback(() => {
        lastRead.current = Date.now()
        controller.current?.abort()
        const ac = new AbortController()
        controller.current = ac
        void getQuota(slug, ac.signal).then((response) => {
            if (response.aborted || !response.result || !response.data) {
                return
            }
            setQuota(response.data)
        })
    }, [slug])

    useEffect(() => {
        setQuota(null)
        refresh()
        const timer = window.setInterval(() => {
            if (document.visibilityState === 'visible') {
                refresh()
            }
        }, POLL_MS)
        const onVisible = () => {
            if (document.visibilityState === 'visible') {
                refresh()
            }
        }
        document.addEventListener('visibilitychange', onVisible)
        return () => {
            window.clearInterval(timer)
            document.removeEventListener('visibilitychange', onVisible)
            controller.current?.abort()
        }
    }, [refresh])

    /** A read on hover or click, at most one every 2 s. */
    const peek = useCallback(() => {
        if (Date.now() - lastRead.current >= EAGER_GAP_MS) {
            refresh()
        }
    }, [refresh])

    return { quota, refresh, peek }
}
