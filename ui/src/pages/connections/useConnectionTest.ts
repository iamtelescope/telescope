import { useEffect, useRef, useState } from 'react'

import {
    secretKeys,
    testNewConnection,
    testSavedConnection,
    type Connection,
    type ConnectionData,
    type MatchedContext,
    type SecretPatch,
} from '@/api/connections'

export interface TestVerdict {
    ok: boolean
    message: string
}

export interface MatchedContexts {
    matched: MatchedContext[]
    total: number
}

/**
 * A green result must never be read as a verdict on the stored row: when a
 * saved connection is tested with some secrets left blank, the server uses the
 * STORED values, so the result names which ones came from storage.
 */
export function storageScopeNote(
    connection: Connection | undefined,
    kind: string,
    data: ConnectionData,
    secrets: SecretPatch,
): string {
    if (!connection) {
        return ''
    }
    const fromStorage = secretKeys(kind, data)
        .filter((key) => !Object.prototype.hasOwnProperty.call(secrets, key))
        .filter((key) => connection.secrets?.[key]?.set === true)
    if (fromStorage.length === 0) {
        return ''
    }
    const names = fromStorage.map((k) => k.replace(/_/g, ' ')).join(', ')
    return `Tested using the stored ${names}; the rest of the configuration is as shown above.`
}

interface UseConnectionTestArgs {
    kind: string
    data: ConnectionData
    secrets: SecretPatch
    connection?: Connection
}

/**
 * Owns the test-connectivity exchange so the button and the results can be
 * rendered in different places -- the wizard puts matched contexts in an aside
 * beside the form, which a single self-contained panel could not do.
 */
export function useConnectionTest({ kind, data, secrets, connection }: UseConnectionTestArgs) {
    const [loading, setLoading] = useState(false)
    const [verdict, setVerdict] = useState<TestVerdict | null>(null)
    const [note, setNote] = useState('')
    const [contexts, setContexts] = useState<MatchedContexts | null>(null)

    /**
     * Identity of the configuration a verdict belongs to. A green "Connection
     * succeeded" is about the host, port and credentials that were on screen
     * when it was pressed; leaving it up after any of those change asserts
     * something that was never tested.
     */
    const identity = JSON.stringify({ kind, data, secrets, slug: connection?.slug })

    /**
     * Which run owns the state. Two tests started in quick succession can land
     * out of order, and the response carries nothing that identifies its
     * request -- so a stale reply would otherwise report on a configuration the
     * user has already moved on from.
     */
    const runToken = useRef(0)

    useEffect(() => {
        // Bumped as well as cleared: a test already in flight was started
        // against the previous configuration, so its reply must be dropped
        // rather than allowed to land as a verdict on this one.
        runToken.current += 1
        setLoading(false)
        setVerdict(null)
        setNote('')
        setContexts(null)
    }, [identity])

    const run = async () => {
        const token = runToken.current + 1
        runToken.current = token

        setLoading(true)
        setNote(storageScopeNote(connection, kind, data, secrets))
        setContexts(null)

        const response = connection
            ? await testSavedConnection(connection.slug, { kind, data, secrets })
            : await testNewConnection(kind, data, secrets)

        // Superseded: a newer run is in flight, or the form changed underneath
        // this one. Either way this answer is about something else now.
        if (runToken.current !== token) {
            return
        }

        setLoading(false)

        // A field-validation failure comes back with result:true, so it has to
        // be checked before the payload is treated as a verdict.
        if (response.result && !response.validation.result) {
            const fields = Object.entries(response.validation.fields)
                .map(([field, message]) => `${field}: ${message}`)
                .join('; ')
            setVerdict({ ok: false, message: fields || 'Validation failed' })
            return
        }
        if (!response.result) {
            setVerdict({ ok: false, message: response.errors.join('; ') || 'Request failed' })
            return
        }

        // Kubernetes reports which contexts the filter kept. Keep them on
        // failure too -- "0 of 12 matched" is the diagnosis, not a footnote.
        const matched = response.data?.matched_contexts
        if (Array.isArray(matched)) {
            setContexts({ matched, total: response.data?.total_contexts ?? matched.length })
        }

        if (response.data?.result === true) {
            setVerdict({ ok: true, message: 'Connection succeeded.' })
            return
        }
        setVerdict({
            ok: false,
            message: response.data?.error || response.errors.join('; ') || 'Connection failed',
        })
    }

    return { loading, verdict, note, contexts, run }
}
