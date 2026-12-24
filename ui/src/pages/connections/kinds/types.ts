import type { Connection, ConnectionData, MatchedContext, PresenceMap, SecretPatch } from '@/api/connections'
import type { ContextFilterEdit } from '../useContextFilter'

/** Per-field validation messages keyed by the server's field names. */
export type FieldErrors = Record<string, string>

export interface KindFormProps {
    /** Present when editing; absent when creating. */
    connection?: Connection
    data: ConnectionData
    onDataChange: (data: ConnectionData) => void
    /** Sparse: only keys the user has touched. */
    secrets: SecretPatch
    onSecretsChange: (secrets: SecretPatch) => void
    errors: FieldErrors
    /** Results of the last connectivity test, where the kind reports any. */
    testedContexts?: MatchedContext[]
    /** The kubeconfig's context filter, in the parts the form edits. */
    contextFilter?: ContextFilterEdit
    disabled?: boolean
}

export function presenceOf(
    secrets: PresenceMap | undefined,
    key: string,
): {
    stored: boolean
    unreadable: boolean
} {
    const entry = secrets?.[key]
    return { stored: entry?.set === true, unreadable: entry?.unreadable === true }
}
