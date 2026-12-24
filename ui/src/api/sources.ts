import { http, type UIResponse } from './http'
import type { ConnectionKind, RoleBinding, SubjectKind } from './connections'
import type { MetadataStatus } from './explorer'
import { withListParams, type ListParams, type Page } from './listing'

/**
 * A source column as the server stores it. On the wire `columns` is an OBJECT
 * keyed by column name; the wizard works with an array so rows can be reordered
 * and edited before a name exists, and converts at the boundary.
 */
export interface SourceColumn {
    display_name: string
    type: string
    values: string
    autocomplete: boolean
    suggest: boolean
    jsonstring: boolean
    group_by: boolean
    facet: boolean
    /** What the column holds, plain text; filled from the column comment on autoload. */
    description: string
}

/** The server's cap on a column description, in characters. */
export const MAX_COLUMN_DESCRIPTION = 1024

/** The array form used inside the wizard. */
export interface ColumnDraft extends SourceColumn {
    name: string
}

export type SourceColumnMap = Record<string, SourceColumn>

/** Severity extraction: pull a level out of the body before JSON parsing. */
export type SeverityExtractRule =
    | { type: 'json'; path: string[] }
    | { type: 'regex'; pattern: string; group?: number; case_insensitive?: boolean }

export interface SeverityRemapRule {
    pattern: string
    value: string
    case_insensitive: boolean
}

export interface SeverityRules {
    extract: SeverityExtractRule[]
    remap: SeverityRemapRule[]
}

export const SEVERITY_LEVELS = ['UNKNOWN', 'FATAL', 'ERROR', 'CRITICAL', 'WARN', 'INFO', 'DEBUG', 'TRACE'] as const

export type SourceData = Record<string, unknown>

export type SourceType = 'logs' | 'generic'

export type ScopeValuesKind = 'source' | 'list' | 'any'

export type ScopeValueCase = 'lower' | 'upper'

export interface ScopeField {
    column: string
    required: boolean
    values: ScopeValuesKind
    list?: string[]
    source?: string
    source_column?: string
    source_filter?: string
    source_case?: ScopeValueCase
    depends_on?: string
    /** People can give a value that is not among the offered ones. */
    allow_other?: boolean
}

export interface Source {
    kind: ConnectionKind
    type: SourceType
    scope: ScopeField[]
    slug: string
    name: string
    description: string
    time_column: string
    date_column: string
    severity_column: string
    severity_rules: SeverityRules | null
    columns: SourceColumnMap
    default_chosen_columns: string[]
    execute_query_on_open: boolean
    /** Whether the kind can run raw SQL at all — ClickHouse and StarRocks only. */
    support_raw_query: boolean
    /** Null when the caller cannot read the connection. */
    connection: { slug: string; name: string } | null
    data: SourceData
    permissions: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export type SourceListEntry = Source

/**
 * `sort` takes `name`, `slug` or `kind` -- the table's sortable column ids, so
 * a header click maps straight onto it.
 */
export interface SourceListParams extends ListParams {
    /** `use` keeps only the sources the caller can query; the default is `read`. */
    access?: 'read' | 'use'
    type?: SourceType
}

export interface SourcePayload {
    kind: string
    type: SourceType
    scope: ScopeField[]
    slug: string
    name: string
    description: string
    time_column: string
    date_column: string
    severity_column: string
    severity_rules: SeverityRules | null
    default_chosen_columns: string[]
    execute_query_on_open: boolean
    columns: SourceColumnMap
    /** The connection slug. Empty on an update keeps the connection the source has. */
    connection: string
    data: SourceData
}

export function listSources(
    params: SourceListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<SourceListEntry>>> {
    return http.get<Page<SourceListEntry>>(withListParams('/ui/v1/sources', { ...params }), signal)
}

/**
 * How a source's background metadata collection is doing. Null for the kinds
 * that have none -- ClickHouse and StarRocks query their storage directly.
 *
 * Read-gated, unlike the explorer's own view of the same status: whether a
 * source is being kept up to date is a question about the source, and somebody
 * who administers one without querying it still has to be able to see it.
 */
export function getSourceMetadataStatus(
    slug: string,
    signal?: AbortSignal,
): Promise<UIResponse<MetadataStatus | null>> {
    return http.get<MetadataStatus | null>(`/ui/v1/sources/${encodeURIComponent(slug)}/metadata-status`, signal)
}

/** One Kubernetes context as the collector last left it. */
export interface CollectionContext {
    context: string
    /** `pending` when nothing was collected under the current configuration. */
    state: 'cold' | 'syncing' | 'ready' | 'degraded' | 'error' | 'pending'
    synced_at: string | null
    error?: string
    namespaces: number
    pods: number
    containers: number
    /** Counted since the configuration of the source last changed. */
    watch_failures: number
    write_failures: number
    last_event_at: string | null
}

export interface CollectionStatus {
    collector: MetadataStatus['collector']
    /** Which server process collects now; null when none ever did. */
    lease: { owner: string; renewed_at: string; expires_at: string } | null
    contexts: CollectionContext[]
}

/** What the collector of a Kubernetes source did, context by context. Read-gated. */
export function getSourceCollection(slug: string, signal?: AbortSignal): Promise<UIResponse<CollectionStatus>> {
    return http.get<CollectionStatus>(`/ui/v1/sources/${encodeURIComponent(slug)}/collection`, signal)
}

export interface CollectedPod {
    context: string
    namespace: string
    pod: string
    phase: string
    node: string
    workload_kind: string
    workload: string
}

/** The pods the collector holds, from the database: no cluster is asked. Read-gated. */
export function listCollectedPods(
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<CollectedPod>>> {
    return http.get<Page<CollectedPod>>(
        withListParams(`/ui/v1/sources/${encodeURIComponent(slug)}/collected-pods`, { ...params }),
        signal,
    )
}

export function getSource(slug: string, signal?: AbortSignal): Promise<UIResponse<Source>> {
    return http.get<Source>(`/ui/v1/sources/${encodeURIComponent(slug)}`, signal)
}

/** What a save answers with; `warnings` is what the change breaks without being refused. */
export interface SavedSource {
    slug: string
    warnings?: string[]
}

export function createSource(payload: SourcePayload): Promise<UIResponse<SavedSource>> {
    return http.post<SavedSource>('/ui/v1/sources', payload)
}

export function updateSource(slug: string, payload: SourcePayload): Promise<UIResponse<SavedSource>> {
    return http.patch<SavedSource>(`/ui/v1/sources/${encodeURIComponent(slug)}`, payload)
}

export function deleteSource(slug: string): Promise<UIResponse<null>> {
    return http.del<null>(`/ui/v1/sources/${encodeURIComponent(slug)}`)
}

/** One column as the datasource reports it when introspecting the target. */
export interface SchemaColumn {
    name: string
    display_name: string
    values: string
    type: string
    jsonstring: boolean
    autocomplete: boolean
    suggest: boolean
    group_by: boolean
    facet: boolean
    description: string
}

/**
 * Introspect the target and return its columns. The body is kind-specific:
 * always `connection` (the connection slug), plus database/table (and catalog for StarRocks) or
 * namespace for Kubernetes.
 */
export function getSourceSchema(
    kind: string,
    body: Record<string, unknown>,
    signal?: AbortSignal,
): Promise<UIResponse<SchemaColumn[]>> {
    return http.post<SchemaColumn[]>(`/ui/v1/services/get-source-schema/${kind}`, body, signal)
}

export interface ContextNamespaces {
    context: string
    namespaces: string[]
    /** Why this context gave no namespaces; the others are still there. */
    error?: string
}

export interface NamespacePreview {
    contexts: ContextNamespaces[]
    error?: string
}

/**
 * The namespaces that unsaved namespace settings of a source keep, asked from
 * every cluster of the connection. Gated on Connection.USE.
 */
export function previewNamespaces(
    connection: string,
    data: { namespace: string; namespace_label_selector: string; namespace_field_selector: string },
    signal?: AbortSignal,
): Promise<UIResponse<NamespacePreview>> {
    return http.post<NamespacePreview>('/ui/v1/services/preview-namespaces/kubernetes', { connection, data }, signal)
}

export const canEditSource = (source: Source) => source.permissions.includes('edit')
export const canDeleteSource = (source: Source) => source.permissions.includes('delete')
export const canGrantSource = (source: Source) => source.permissions.includes('grant')
export const canManageSourceGuardrails = (source: Source) => source.permissions.includes('manage_guardrails')
export const canManageSavedViews = (source: Source) => source.permissions.includes('manage_saved_views')

/**
 * Whether this caller may actually QUERY the source, as opposed to seeing that
 * it exists. The `tlsc-viewer` and `tlsc-editor` roles carry `read` without `use` (see
 * Roles[RoleKindSource] in server/internal/rbac/roles.go), so a source can be
 * listed and inspected by someone for whom every explorer request would 403.
 */
export const canUseSource = (source: Source) => source.permissions.includes('use')

/**
 * Raw SQL needs BOTH the grant and a kind that supports it — the permission
 * alone is meaningless on a Docker or Kubernetes source.
 */
export const canRawQuery = (source: Source) => source.permissions.includes('raw_query') && source.support_raw_query

/**
 * The kinds whose severity comes from the severity rules of the source, not
 * from a column -- the server's `severityRules` capability.
 */
export const severityFromRules = (kind: string) => kind === 'docker' || kind === 'kubernetes'

/** One page of one subject kind's bindings -- see listRoleBindings in ./connections. */
export function listSourceRoleBindings(
    slug: string,
    params: ListParams & { subject: SubjectKind },
    signal?: AbortSignal,
): Promise<UIResponse<Page<RoleBinding>>> {
    return http.get<Page<RoleBinding>>(
        withListParams(`/ui/v1/sources/${encodeURIComponent(slug)}/role-bindings`, { ...params }),
        signal,
    )
}

export function grantSourceRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<null>> {
    return http.post<null>(`/ui/v1/sources/${encodeURIComponent(slug)}/grant-role`, { subject, role })
}

export function revokeSourceRole(
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
): Promise<UIResponse<null>> {
    return http.post<null>(`/ui/v1/sources/${encodeURIComponent(slug)}/revoke-role`, { subject, role })
}

/** Wire form (object keyed by name) <-> wizard form (ordered array). */
export function columnsToDrafts(columns: SourceColumnMap | undefined): ColumnDraft[] {
    if (!columns) {
        return []
    }
    return Object.entries(columns).map(([name, column]) => ({
        name,
        display_name: column.display_name ?? '',
        type: column.type ?? '',
        values: column.values ?? '',
        autocomplete: column.autocomplete ?? false,
        suggest: column.suggest ?? false,
        jsonstring: column.jsonstring ?? false,
        group_by: column.group_by ?? false,
        facet: column.facet ?? false,
        description: column.description ?? '',
    }))
}

export function draftsToColumns(drafts: ColumnDraft[]): SourceColumnMap {
    const out: SourceColumnMap = {}
    for (const draft of drafts) {
        out[draft.name] = {
            display_name: draft.display_name || '',
            type: draft.type,
            values: draft.values || '',
            autocomplete: draft.autocomplete,
            suggest: draft.suggest,
            jsonstring: draft.jsonstring,
            group_by: draft.group_by,
            facet: draft.facet,
            description: draft.description.trim(),
        }
    }
    return out
}
