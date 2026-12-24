import { useEffect, useMemo, useRef, useState } from 'react'

import {
    listContexts,
    testContext,
    type Connection,
    type ConnectionData,
    type ListedContext,
    type SecretPatch,
} from '@/api/connections'
import type { UIResponse } from '@/api/http'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { evaluateContextFilter } from './contextFilter'
import { storageScopeNote } from './useConnectionTest'

export type ContextTest = { state: 'running' } | { state: 'ok' } | { state: 'failed'; message: string }

const defaultParallel = 20
const filterDelay = 400

function refusal(response: UIResponse<unknown>): string {
    if (response.result && response.validation.result) {
        return ''
    }
    const fields = Object.entries(response.validation.fields).map(([field, message]) => `${field}: ${message}`)
    return [...response.errors, ...fields, ...response.validation.non_field].join('; ') || 'Request failed'
}

interface UseKubeContextsArgs {
    kind: string
    data: ConnectionData
    secrets: SecretPatch
    connection?: Connection
}

/**
 * The contexts of a kubeconfig in the connection form: the list, which of them
 * the filter keeps, and the tests of single contexts.
 *
 * The list belongs to the kubeconfig, not to the filter. So an edit of the
 * filter keeps the list and the results and only moves the marks; any other
 * edit drops all of it, because it says nothing about the new kubeconfig.
 */
export function useKubeContexts({ kind, data, secrets, connection }: UseKubeContextsArgs) {
    const { context_filter: rawFilter, max_concurrent_requests: rawParallel, ...target } = data
    const filter = String(rawFilter ?? '')
    const identity = JSON.stringify({ kind, target, secrets, slug: connection?.slug })
    const draft = { kind, data, secrets }

    const [loading, setLoading] = useState(false)
    const [error, setError] = useState('')
    /** The filter that `error` is the answer to. */
    const [errorOf, setErrorOf] = useState('')
    const [listed, setListed] = useState<ListedContext[] | null>(null)
    /** The filter that the `matched` marks of `listed` are for. */
    const [listedFilter, setListedFilter] = useState('')
    const [tests, setTests] = useState<Record<string, ContextTest>>({})
    const [run, setRun] = useState<{ done: number; total: number } | null>(null)

    const listing = useRef<AbortController | null>(null)
    const testing = useRef<AbortController | null>(null)
    const single = useRef<AbortController | null>(null)

    useEffect(() => {
        listing.current?.abort()
        testing.current?.abort()
        single.current?.abort()
        setLoading(false)
        setError('')
        setListed(null)
        setTests({})
        setRun(null)
    }, [identity])

    useEffect(
        () => () => {
            listing.current?.abort()
            testing.current?.abort()
            single.current?.abort()
        },
        [],
    )

    const beginListing = () => {
        listing.current?.abort()
        const ac = new AbortController()
        listing.current = ac
        return ac
    }

    const load = async () => {
        const ac = beginListing()
        setLoading(true)
        const response = await listContexts(connection?.slug, draft, ac.signal)
        if (ac.signal.aborted) {
            return
        }
        setLoading(false)
        const failed = refusal(response) || response.data?.error || ''
        const contexts = response.data?.contexts ?? []
        setError(failed)
        setErrorOf(filter)
        // A filter that the server cannot read matches nothing in its answer,
        // which is not a result: the last known marks stay.
        if (failed && (listed || contexts.length === 0)) {
            return
        }
        setListed(contexts)
        setListedFilter(filter)
    }

    const outcome = useMemo(
        () => (listed && filter !== listedFilter ? evaluateContextFilter(filter, listed) : null),
        [listed, filter, listedFilter],
    )

    /*
     * The filter the browser cannot read goes to the server, once the typing
     * stops. No cluster is asked for it.
     */
    const latestLoad = useRef(load)
    latestLoad.current = load
    const askServer = outcome?.state === 'server'
    useAbortableEffect(
        (signal) => {
            if (!askServer) {
                return
            }
            const listing = beginListing()
            setLoading(false)
            const timer = setTimeout(() => void latestLoad.current(), filterDelay)
            for (const stopped of [signal, listing.signal]) {
                stopped.addEventListener('abort', () => clearTimeout(timer))
            }
        },
        [askServer, filter],
    )

    // While a filter is unfinished the last known marks stay.
    const lastMarks = useRef<ListedContext[] | null>(null)
    const contexts = useMemo(() => {
        if (!listed) {
            return null
        }
        if (!outcome) {
            return listed
        }
        if (outcome.state === 'done') {
            return listed.map((c) => ({ ...c, matched: outcome.matched.has(c.name) }))
        }
        return lastMarks.current ?? listed
    }, [listed, outcome])
    lastMarks.current = contexts

    const mark = (name: string, test: ContextTest | undefined) =>
        setTests(({ [name]: _, ...rest }) => (test ? { ...rest, [name]: test } : rest))

    const testOne = async (name: string, signal: AbortSignal) => {
        mark(name, { state: 'running' })
        const response = await testContext(connection?.slug, draft, name, signal)
        if (signal.aborted) {
            mark(name, undefined)
            return
        }
        const refused = refusal(response)
        if (!refused && response.data?.result) {
            mark(name, { state: 'ok' })
            return
        }
        mark(name, { state: 'failed', message: refused || response.data?.error || 'The test failed' })
    }

    const test = (name: string) => {
        if (!single.current || single.current.signal.aborted) {
            single.current = new AbortController()
        }
        void testOne(name, single.current.signal)
    }

    const matched = contexts?.filter((c) => c.matched) ?? []

    const testAll = async () => {
        testing.current?.abort()
        const ac = new AbortController()
        testing.current = ac
        const queue = matched.map((c) => c.name)
        const total = queue.length
        let done = 0
        setRun({ done, total })
        const worker = async () => {
            for (let name = queue.shift(); name !== undefined && !ac.signal.aborted; name = queue.shift()) {
                await testOne(name, ac.signal)
                if (!ac.signal.aborted) {
                    done += 1
                    setRun({ done, total })
                }
            }
        }
        const parallel = Math.max(1, Number(rawParallel) || defaultParallel)
        await Promise.all(Array.from({ length: Math.min(parallel, total) }, worker))
        if (testing.current === ac) {
            setRun(null)
        }
    }

    // An error of the list is about the filter it was asked with.
    const shownError = !listed || errorOf === filter ? error : ''

    return {
        loading,
        error: shownError,
        contexts,
        matched,
        /** False while the marks are of an earlier filter. */
        current: !shownError && (!outcome || outcome.state === 'done'),
        invalid: outcome?.state === 'invalid',
        note: listed ? storageScopeNote(connection, kind, data, secrets) : '',
        filter,
        tests,
        run,
        load,
        test,
        testAll,
        cancel: () => testing.current?.abort(),
    }
}

export type KubeContexts = ReturnType<typeof useKubeContexts>
