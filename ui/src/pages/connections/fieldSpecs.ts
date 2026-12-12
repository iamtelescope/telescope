import { kubernetesAuthMode, secretKeys, type ConnectionData } from '@/api/connections'

/**
 * How a connection's stored configuration is presented on the detail page.
 *
 * Raw wire keys (`ca_cert`, `server_host_name`) are not labels. Every field the
 * kind supports is listed unconditionally, including ones that are unset and
 * ones the form only reveals behind a toggle, so an operator sees the whole
 * shape of a target rather than guessing what is missing. Progressive
 * disclosure belongs to the form; a summary that hides rows just looks
 * different depending on unrelated settings.
 *
 * `showWhen` is the narrow exception, for a field that would state something
 * UNTRUE rather than merely absent. "Verify certificate: Enabled" on a
 * plaintext connection is the case: verify only describes a TLS handshake, so
 * with SSL off the row is not an empty value, it is a wrong one.
 *
 * Secrets are NOT in here -- they render in their own block, because
 * "write-only, presence is all we can show" is a property of the whole group
 * and is clearer stated once than repeated per row.
 */
export interface FieldSpec {
    /** Human label. */
    label: string
    /** A key in `connection.data`. */
    key: string
    /** Rendered as Enabled/Disabled rather than a value. */
    boolean?: boolean
    /** Multi-line values (certificates) render in a monospace block. */
    block?: boolean
    /**
     * The value is a FlyQL expression, not a plain string, and is coloured the
     * way the editor that authored it colours it. Mirrors `flyql` on
     * SourceSummary's target rows.
     */
    flyql?: 'query' | 'columns'
    /** Omitted from the summary when this returns false. See the note above. */
    showWhen?: (data: Record<string, unknown>) => boolean
}

/** TLS settings describe a handshake that does not happen without SSL. */
const whenSSL = (data: Record<string, unknown>) => Boolean(data?.ssl)

const SQL_FIELDS: FieldSpec[] = [
    { label: 'Host', key: 'host' },
    { label: 'Port', key: 'port' },
    { label: 'User', key: 'user' },
    { label: 'SSL', key: 'ssl', boolean: true },
    { label: 'Verify certificate', key: 'verify', boolean: true, showWhen: whenSSL },
    { label: 'CA certificate', key: 'ca_cert', block: true, showWhen: whenSSL },
    { label: 'Client certificate', key: 'client_cert', block: true, showWhen: whenSSL },
    { label: 'Server host name', key: 'server_host_name', showWhen: whenSSL },
]

/** Each auth mode of a Kubernetes connection has its own fields. */
const whenCredentials = (data: Record<string, unknown>) => kubernetesAuthMode(data) === 'credentials'
const whenKubeconfig = (data: Record<string, unknown>) => kubernetesAuthMode(data) === 'kubeconfig'

const FIELDS_BY_KIND: Record<string, FieldSpec[]> = {
    clickhouse: SQL_FIELDS,
    starrocks: SQL_FIELDS,
    docker: [{ label: 'Address', key: 'address' }],
    kubernetes: [
        { label: 'Auth mode', key: 'auth_mode' },
        { label: 'Server', key: 'server', showWhen: whenCredentials },
        { label: 'CA certificate', key: 'ca_data', block: true, showWhen: whenCredentials },
        { label: 'TLS server name', key: 'tls_server_name', showWhen: whenCredentials },
        { label: 'Client certificate', key: 'client_cert_data', block: true, showWhen: whenCredentials },
        { label: 'Kubeconfig path', key: 'kubeconfig_path', showWhen: whenKubeconfig },
        { label: 'Kubeconfig hash', key: 'kubeconfig_hash', showWhen: whenKubeconfig },
        { label: 'Context filter', key: 'context_filter', flyql: 'query', showWhen: whenKubeconfig },
        { label: 'Max concurrent requests', key: 'max_concurrent_requests' },
    ],
}

/** Human labels for the secret keys, which are shown in their own block. */
const SECRET_LABELS: Record<string, string> = {
    password: 'Password',
    client_cert_key: 'Client certificate key',
    kubeconfig: 'Kubeconfig',
    token: 'Token',
    client_key_data: 'Client certificate key',
}

/**
 * Keyed on a plain kind rather than a saved Connection, so the wizard's review
 * step (which has no Connection yet) renders identically to the detail page.
 */
export function fieldsForKind(kind: string, data?: ConnectionData): FieldSpec[] {
    const specs = FIELDS_BY_KIND[kind] ?? []
    if (!data) {
        return specs
    }
    const bag = data as Record<string, unknown>
    return specs.filter((spec) => !spec.showWhen || spec.showWhen(bag))
}

export function secretsForKind(kind: string, data?: ConnectionData): { key: string; label: string }[] {
    return secretKeys(kind, data).map((key) => ({ key, label: SECRET_LABELS[key] ?? key }))
}
