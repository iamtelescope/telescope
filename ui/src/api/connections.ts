import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

export type ConnectionKind = 'clickhouse' | 'starrocks' | 'docker' | 'kubernetes'

export const CONNECTION_KINDS: ConnectionKind[] = ['clickhouse', 'starrocks', 'docker', 'kubernetes']

export const KIND_LABELS: Record<ConnectionKind, string> = {
    clickhouse: 'ClickHouse',
    starrocks: 'StarRocks',
    docker: 'Docker',
    kubernetes: 'Kubernetes',
}

// Mirrors secretKeysByKind and kubernetesSecretKeysByMode in
// server/internal/domain/connections/secrets.go.
export const SECRET_KEYS_BY_KIND: Record<ConnectionKind, string[]> = {
    clickhouse: ['password', 'client_cert_key'],
    starrocks: ['password', 'client_cert_key'],
    kubernetes: ['token', 'client_key_data', 'kubeconfig'],
    docker: [],
}

export type KubernetesAuthMode = 'credentials' | 'kubeconfig' | 'in_cluster'

const KUBERNETES_SECRET_KEYS: Record<KubernetesAuthMode, string[]> = {
    credentials: ['token', 'client_key_data'],
    kubeconfig: ['kubeconfig'],
    in_cluster: [],
}

/** A row saved before the auth modes has none, and is a kubeconfig. */
export function kubernetesAuthMode(data: ConnectionData | undefined): KubernetesAuthMode {
    if (data?.auth_mode === 'credentials' || data?.auth_mode === 'in_cluster') {
        return data.auth_mode
    }
    return 'kubeconfig'
}

/** A kubeconfig read from a file on the server: then no kubeconfig content is stored. */
export function kubeconfigFromPath(data: ConnectionData | undefined): boolean {
    return kubernetesAuthMode(data) === 'kubeconfig' && String(data?.kubeconfig_path ?? '') !== ''
}

/**
 * The secrets of a kind. With `data`, only the ones that configuration uses: a
 * Kubernetes connection keeps the secrets of its auth mode and no other, and a
 * kubeconfig read from a path has none.
 */
export function secretKeys(kind: string, data?: ConnectionData): string[] {
    if (kind === 'kubernetes' && data) {
        return kubeconfigFromPath(data) ? [] : KUBERNETES_SECRET_KEYS[kubernetesAuthMode(data)]
    }
    return SECRET_KEYS_BY_KIND[kind as ConnectionKind] ?? []
}

/** What GET returns for a secret: presence only, never the value. */
export interface SecretPresence {
    set: boolean
    /** Stored secrets exist but cannot be decrypted. NOT the same as unset. */
    unreadable?: boolean
    revision?: string
    changed_at?: string
}

export type PresenceMap = Record<string, SecretPresence>

export type ConnectionData = Record<string, unknown>

export interface Connection {
    kind: ConnectionKind
    slug: string
    name: string
    description: string
    data: ConnectionData
    secrets: PresenceMap
    created_at: string
    updated_at: string
    permissions: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/**
 * Sparse secret patch. A key is present ONLY if the user touched that field.
 *   absent  -> server keeps the stored value
 *   value   -> replaces
 *   ''/null -> clears
 * Sending '' for an untouched key would silently wipe a stored credential,
 * which is why "touched" is tracked separately from "value" in the forms.
 */
export type SecretPatch = Record<string, string | null>

interface ConnectionPayload {
    kind: string
    slug: string
    name: string
    description: string
    data: ConnectionData
    secrets?: SecretPatch
}

/** Secrets must never travel inside `data`. */
function stripSecrets(kind: string, data: ConnectionData): ConnectionData {
    const keys = secretKeys(kind)
    if (keys.length === 0) {
        return data
    }
    return Object.fromEntries(Object.entries(data).filter(([key]) => !keys.includes(key)))
}

/** Drops anything that is not a secret this configuration uses. */
function touchedSecrets(kind: string, data: ConnectionData, secrets: SecretPatch): SecretPatch {
    const keys = secretKeys(kind, data)
    return Object.fromEntries(Object.entries(secrets).filter(([key]) => keys.includes(key)))
}

function buildPayload(input: {
    kind: string
    slug: string
    name: string
    description: string
    data: ConnectionData
    secrets: SecretPatch
}): ConnectionPayload {
    const payload: ConnectionPayload = {
        kind: input.kind,
        slug: input.slug,
        name: input.name,
        description: input.description,
        data: stripSecrets(input.kind, input.data),
    }
    const touched = touchedSecrets(input.kind, input.data, input.secrets)
    // Omit entirely when nothing was touched, so the server keeps everything.
    if (Object.keys(touched).length > 0) {
        payload.secrets = touched
    }
    return payload
}

/** Entries omit `data`/`secrets`; the list endpoint returns a lighter shape. */
export interface ConnectionListEntry {
    kind: ConnectionKind
    slug: string
    name: string
    description: string
    created_at: string
    updated_at: string
    permissions: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

// Per-connection permissions are bare verbs: 'edit', 'delete', 'grant', 'manage_guardrails'.
export const canEdit = (c: { permissions: string[] }) => c.permissions.includes('edit')
export const canDelete = (c: { permissions: string[] }) => c.permissions.includes('delete')
export const canGrant = (c: { permissions: string[] }) => c.permissions.includes('grant')
export const canManageGuardrails = (c: { permissions: string[] }) => c.permissions.includes('manage_guardrails')

/**
 * `sort` takes `name`, `slug`, `kind`, `created_at` or `updated_at` -- the
 * table's sortable column ids.
 */
export interface ConnectionListParams extends ListParams {
    /** `use` keeps only the connections a source can be bound to; the default is `read`. */
    access?: 'read' | 'use'
    kind?: ConnectionKind
}

export function listConnections(
    params: ConnectionListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<ConnectionListEntry>>> {
    return http.get<Page<ConnectionListEntry>>(withListParams('/ui/v1/connections', { ...params }), signal)
}

export function getConnection(slug: string, signal?: AbortSignal): Promise<UIResponse<Connection>> {
    return http.get<Connection>(`/ui/v1/connections/${slug}`, signal)
}

export function deleteConnection(slug: string): Promise<UIResponse<never>> {
    return http.del<never>(`/ui/v1/connections/${slug}`)
}

/** A service account is granted roles like a person, and listed apart from people. */
export type SubjectKind = 'user' | 'service_account' | 'group'

export interface RoleBindingUser {
    username: string
    /** 'user' or 'service_account'. */
    kind: string
    first_name: string
    last_name: string
}

export interface RoleBindingGroup {
    slug: string
    name: string
}

/** One row per (subject, role) pair — the UI groups them by subject. */
export interface RoleBinding {
    user: RoleBindingUser | null
    group: RoleBindingGroup | null
    connection: string
    role: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/**
 * One page of one subject kind's bindings: `subject` is required. `sort` takes
 * `name` or `role`; `q` matches the subject's name (and a user's full name) and
 * the role.
 */
export function listRoleBindings(
    slug: string,
    params: ListParams & { subject: SubjectKind },
    signal?: AbortSignal,
): Promise<UIResponse<Page<RoleBinding>>> {
    return http.get<Page<RoleBinding>>(
        withListParams(`/ui/v1/connections/${slug}/role-bindings`, { ...params }),
        signal,
    )
}

// Subjects are addressed by username (people, service accounts) or slug
// (groups), not id -- so /rbac/simple-users and /rbac/simple-groups (which
// carry no ids) are usable for these pickers.

export function grantConnectionRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<never>> {
    return http.post<never>(`/ui/v1/connections/${slug}/grant-role`, { subject, role })
}

export function revokeConnectionRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<never>> {
    return http.post<never>(`/ui/v1/connections/${slug}/revoke-role`, { subject, role })
}

export function createConnection(input: {
    kind: string
    slug: string
    name: string
    description: string
    data: ConnectionData
    secrets: SecretPatch
}): Promise<UIResponse<{ slug: string }>> {
    return http.post<{ slug: string }>('/ui/v1/connections', buildPayload(input))
}

export function updateConnection(
    slug: string,
    input: {
        kind: string
        slug: string
        name: string
        description: string
        data: ConnectionData
        secrets: SecretPatch
    },
): Promise<UIResponse<{ slug: string }>> {
    return http.patch<{ slug: string }>(`/ui/v1/connections/${slug}`, buildPayload(input))
}

/** One kubeconfig context that survived the connection's context_filter. */
export interface MatchedContext {
    name: string
    cluster: string
    user: string
    namespace: string
}

export interface TestResult {
    result: boolean
    error?: string
    /** Kubernetes only: which contexts the filter kept, and how many exist. */
    matched_contexts?: MatchedContext[]
    total_contexts?: number
    [key: string]: unknown
}

/**
 * Unsaved connection. NOTE the body is FLAT -- data and secrets spread into one
 * object -- unlike the saved-connection endpoint below. Gated on
 * global_create_connection.
 */
export function testNewConnection(
    kind: string,
    data: ConnectionData,
    secrets: SecretPatch,
): Promise<UIResponse<TestResult>> {
    return http.post<TestResult>(`/ui/v1/services/test-connection/${kind}`, {
        ...stripSecrets(kind, data),
        ...touchedSecrets(kind, data, secrets),
    })
}

/**
 * Saved connection: only retyped secrets travel, the rest come from storage.
 * Gated on Connection.EDIT.
 */
export function testSavedConnection(
    slug: string,
    input: { kind: string; data: ConnectionData; secrets: SecretPatch },
): Promise<UIResponse<TestResult>> {
    return http.post<TestResult>(`/ui/v1/connections/${slug}/test`, draftPayload(input))
}

interface ConnectionDraft {
    kind: string
    data: ConnectionData
    secrets: SecretPatch
}

function draftPayload(draft: ConnectionDraft): { data: ConnectionData; secrets?: SecretPatch } {
    const payload: { data: ConnectionData; secrets?: SecretPatch } = { data: stripSecrets(draft.kind, draft.data) }
    const touched = touchedSecrets(draft.kind, draft.data, draft.secrets)
    if (Object.keys(touched).length > 0) {
        payload.secrets = touched
    }
    return payload
}

/** One kubeconfig context, and whether the connection's context_filter keeps it. */
export interface ListedContext extends MatchedContext {
    matched: boolean
}

export interface ContextList {
    contexts: ListedContext[]
    /** Why the kubeconfig or the filter could not be read. */
    error?: string
}

/**
 * Every context of the kubeconfig, read without a request to any cluster. The
 * rights are those of a test: global_create_connection without a `slug`,
 * Connection.EDIT with one.
 */
export function listContexts(
    slug: string | undefined,
    draft: ConnectionDraft,
    signal?: AbortSignal,
): Promise<UIResponse<ContextList>> {
    const path = slug ? `/ui/v1/connections/${slug}/contexts` : `/ui/v1/services/list-contexts/${draft.kind}`
    return http.post<ContextList>(path, draftPayload(draft), signal)
}

/** One request to the cluster of one context; the server waits up to 30 s. */
export function testContext(
    slug: string | undefined,
    draft: ConnectionDraft,
    context: string,
    signal?: AbortSignal,
): Promise<UIResponse<{ result: boolean; error?: string }>> {
    const path = slug ? `/ui/v1/connections/${slug}/test-context` : `/ui/v1/services/test-context/${draft.kind}`
    return http.post(path, { ...draftPayload(draft), context }, signal)
}

/** Where to look on a ClickHouse or StarRocks connection; `catalog` is StarRocks only. */
export interface BrowseParams extends ListParams {
    catalog?: string
    database?: string
}

/** The databases of a connection, searched by `q`. Gated on Connection.USE. */
export function listConnectionDatabases(
    slug: string,
    params: BrowseParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<string>>> {
    return http.get<Page<string>>(withListParams(`/ui/v1/connections/${slug}/databases`, { ...params }), signal)
}

/** The tables of one database of a connection, searched by `q`. Gated on Connection.USE. */
export function listConnectionTables(
    slug: string,
    params: BrowseParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<string>>> {
    return http.get<Page<string>>(withListParams(`/ui/v1/connections/${slug}/tables`, { ...params }), signal)
}
