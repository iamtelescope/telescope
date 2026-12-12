import type { Connection, ConnectionData, SecretPatch } from '@/api/connections'

/*
 * Mirrors checkRetarget in server/internal/domain/connections/retarget.go:
 * these fields decide where the stored secrets would be sent, so changing any
 * of them means the secrets must come with the request unless the caller holds
 * `retarget`. Name, description and user are not part of it. A Kubernetes
 * connection has a destination only with cluster credentials: a kubeconfig
 * carries its own.
 */
const serverFields: Record<string, string> = {
    host: 'host',
    port: 'port',
    ssl: 'HTTPS',
    verify: 'certificate check',
    ca_cert: 'CA certificate',
    server_host_name: 'server host name',
}

const clusterFields: Record<string, string> = {
    server: 'server',
    ca_data: 'CA certificate',
    tls_server_name: 'TLS server name',
}

function destinationFields(kind: string, d: ConnectionData): Record<string, string> | undefined {
    switch (kind) {
        case 'clickhouse':
        case 'starrocks':
            return serverFields
        case 'kubernetes':
            return d.auth_mode === 'credentials' ? clusterFields : undefined
    }
    return undefined
}

function normalized(key: string, d: ConnectionData): string | number | boolean {
    switch (key) {
        case 'port':
            return Number(d.port ?? 0)
        case 'ssl':
        case 'verify':
            return Boolean(d[key])
    }
    return String(d[key] ?? '')
}

/** The labels of the destination fields that differ, in form order. */
export function changedDestination(kind: string, before: ConnectionData | undefined, after: ConnectionData): string[] {
    if (!before) {
        return []
    }
    const fields = destinationFields(kind, after)
    if (!fields || destinationFields(kind, before) !== fields) {
        return []
    }
    return Object.keys(fields)
        .filter((k) => normalized(k, before) !== normalized(k, after))
        .map((k) => fields[k])
}

export function destinationChanged(kind: string, before: ConnectionData | undefined, after: ConnectionData): boolean {
    return changedDestination(kind, before, after).length > 0
}

/** `after` with every destination field put back to its stored value. */
export function restoreDestination(kind: string, before: ConnectionData, after: ConnectionData): ConnectionData {
    const out = { ...after }
    for (const k of Object.keys(destinationFields(kind, after) ?? {})) {
        if (Object.prototype.hasOwnProperty.call(before, k)) {
            out[k] = before[k]
        } else {
            delete out[k]
        }
    }
    return out
}

/**
 * What a moved connection means for one stored secret:
 * - `none`: the destination is the same, nothing is stored, or the user
 *   already typed or cleared it.
 * - `reenter`: the stored value will not be sent to the new address; the user
 *   must type it again or clear it.
 * - `carry`: the caller holds `retarget`, so the stored value goes along.
 */
export type SecretReentry = 'none' | 'reenter' | 'carry'

export function secretReentry(
    connection: Connection | undefined,
    data: ConnectionData,
    secrets: SecretPatch,
    key: string,
): SecretReentry {
    if (!connection || !destinationChanged(connection.kind, connection.data, data)) {
        return 'none'
    }
    const stored = connection.secrets?.[key]
    if (!stored?.set && !stored?.unreadable) {
        return 'none'
    }
    if (Object.prototype.hasOwnProperty.call(secrets, key)) {
        return 'none'
    }
    return connection.permissions.includes('retarget') ? 'carry' : 'reenter'
}
