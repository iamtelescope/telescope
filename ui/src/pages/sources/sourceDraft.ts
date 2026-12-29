import {
    columnsToDrafts,
    draftsToColumns,
    type ColumnDraft,
    type SeverityRules,
    type ScopeField,
    type Source,
    type SourcePayload,
    type SourceType,
} from '@/api/sources'

/**
 * Everything the wizard collects, in the shape the FORM wants rather than the
 * shape the wire wants. `toPayload` is the single conversion point, so no step
 * needs to know how the server spells things.
 */
/**
 * Mirrors defaultMaxStreams on the server. One query holds one apiserver
 * connection per stream, so the ceiling is what stands between a mis-clicked
 * scope and a cluster.
 */
export const DEFAULT_MAX_STREAMS = 50

/** The longest range that the graph of a table source reads with one query. */
export const DEFAULT_GRAPH_WINDOW_SECONDS = 3600

export const GRAPH_WINDOWS: { seconds: number; text: string }[] = [
    { seconds: 300, text: '5 minutes' },
    { seconds: 900, text: '15 minutes' },
    { seconds: 1800, text: '30 minutes' },
    { seconds: 3600, text: '1 hour' },
    { seconds: 10800, text: '3 hours' },
    { seconds: 21600, text: '6 hours' },
    { seconds: 43200, text: '12 hours' },
    { seconds: 86400, text: '1 day' },
    { seconds: 604800, text: '7 days' },
    { seconds: 2592000, text: '30 days' },
]

/** The API takes any number, so a value that is not on the list is shown as it is. */
export function graphWindowText(seconds: number): string {
    return GRAPH_WINDOWS.find((w) => w.seconds === seconds)?.text ?? `${seconds} seconds`
}

export const DEFAULT_GRAPH_PARALLEL_QUERIES = 2

export const MAX_GRAPH_PARALLEL_QUERIES = 16

export function graphParallelQueries(data: Record<string, unknown> | null | undefined): number {
    return Number(data?.graph_parallel_queries) || DEFAULT_GRAPH_PARALLEL_QUERIES
}

/** What the source says, or the default for a source that says nothing. */
export function graphWindowSeconds(data: Record<string, unknown> | null | undefined): number {
    return Number(data?.graph_window_seconds) || DEFAULT_GRAPH_WINDOW_SECONDS
}

export interface SourceDraft {
    /**
     * Chosen connection slug. Kind drives which fields the steps show. Empty
     * on an edit whose connection the caller cannot read: saving keeps it.
     */
    connectionSlug: string
    kind: string
    sourceType: SourceType
    scope: ScopeField[]

    // Target — only the fields relevant to `kind` are ever sent.
    catalog: string
    database: string
    table: string
    settings: string
    /** The ORDER BY of the row queries; empty for the time column, newest first. */
    orderBy: string
    /** Added to every read: SQL for a table, FlyQL for Docker and Kubernetes. */
    rowFilter: string
    graphWindowSeconds: number
    /** Null while the field is empty; saved as the default. */
    graphParallelQueries: number | null
    namespaceLabelSelector: string
    namespaceFieldSelector: string
    podLabelSelector: string
    podFieldSelector: string
    namespace: string
    /** Kept as text while editing so the field can be emptied. */
    maxStreams: string

    columns: ColumnDraft[]

    timeColumn: string
    dateColumn: string
    severityColumn: string
    severityRules: SeverityRules | null
    /** Comma-separated while editing; split only on submit. */
    defaultChosenColumns: string
    executeQueryOnOpen: boolean

    slug: string
    name: string
    description: string
}

export function emptyDraft(): SourceDraft {
    return {
        connectionSlug: '',
        kind: '',
        sourceType: 'logs',
        scope: [],
        catalog: 'default_catalog',
        database: '',
        table: '',
        settings: '',
        orderBy: '',
        rowFilter: '',
        graphWindowSeconds: DEFAULT_GRAPH_WINDOW_SECONDS,
        graphParallelQueries: DEFAULT_GRAPH_PARALLEL_QUERIES,
        namespaceLabelSelector: '',
        namespaceFieldSelector: '',
        podLabelSelector: '',
        podFieldSelector: '',
        maxStreams: String(DEFAULT_MAX_STREAMS),
        namespace: '',
        columns: [],
        timeColumn: '',
        dateColumn: '',
        severityColumn: '',
        severityRules: null,
        defaultChosenColumns: '',
        executeQueryOnOpen: true,
        slug: '',
        name: '',
        description: '',
    }
}

export function draftFromSource(source: Source): SourceDraft {
    const data = (source.data ?? {}) as Record<string, unknown>
    const str = (key: string) => String(data[key] ?? '')
    return {
        connectionSlug: source.connection?.slug ?? '',
        kind: source.kind,
        sourceType: source.type ?? 'logs',
        scope: source.scope ?? [],
        catalog: str('catalog') || 'default_catalog',
        database: str('database'),
        table: str('table'),
        settings: str('settings'),
        orderBy: str('order_by'),
        rowFilter: str('row_filter'),
        graphWindowSeconds: graphWindowSeconds(data),
        graphParallelQueries: graphParallelQueries(data),
        namespaceLabelSelector: str('namespace_label_selector'),
        namespaceFieldSelector: str('namespace_field_selector'),
        podLabelSelector: str('pod_label_selector'),
        podFieldSelector: str('pod_field_selector'),
        // A source saved before the setting existed carries no value; the
        // server applies the same default, so showing it here is honest rather
        // than a guess.
        maxStreams: String(data.max_streams ?? DEFAULT_MAX_STREAMS),
        namespace: str('namespace'),
        columns: columnsToDrafts(source.columns),
        timeColumn: source.time_column ?? '',
        dateColumn: source.date_column ?? '',
        severityColumn: source.severity_column ?? '',
        severityRules: source.severity_rules ?? null,
        defaultChosenColumns: (source.default_chosen_columns ?? []).join(', '),
        executeQueryOnOpen: source.execute_query_on_open ?? true,
        slug: source.slug,
        name: source.name,
        description: source.description ?? '',
    }
}

/** A table read with SQL: it has a type, scope fields and a graph of several queries. */
export const isTableKind = (kind: string) => kind === 'clickhouse' || kind === 'starrocks'

/** Docker and Kubernetes have a fixed schema, so their steps differ. */
export const hasFixedSchema = (kind: string) => kind === 'docker' || kind === 'kubernetes'

// Takes unknown for the same reason splitValues does: these lists come from a
// server field that is stored unvalidated, so the shape is not guaranteed to be
// the string the type claims.
export function splitColumnList(value: unknown): string[] {
    if (Array.isArray(value)) {
        return value.map((name) => String(name).trim()).filter(Boolean)
    }
    if (typeof value !== 'string' || !value) {
        return []
    }
    return value
        .split(',')
        .map((name) => name.trim())
        .filter(Boolean)
}

/**
 * Column names used more than once, in first-seen order, compared trimmed.
 *
 * `draftsToColumns` keys an object by name, so a duplicate silently overwrites
 * the earlier entry: the payload leaves with fewer columns than the wizard
 * showed, and the server never sees the collision to complain about it.
 */
export function duplicateColumnNames(columns: ColumnDraft[]): string[] {
    const seen = new Set<string>()
    const repeated = new Set<string>()
    for (const column of columns) {
        const name = column.name.trim()
        if (seen.has(name)) {
            repeated.add(name)
        }
        seen.add(name)
    }
    return [...repeated]
}

/** The only place the draft becomes the server's vocabulary. */
export function toPayload(draft: SourceDraft): SourcePayload {
    const data: Record<string, unknown> = {}

    if (isTableKind(draft.kind)) {
        if (draft.kind === 'starrocks') {
            data.catalog = draft.catalog
        }
        data.database = draft.database
        data.table = draft.table
        if (draft.settings) {
            data.settings = draft.settings
        }
        if (draft.sourceType === 'logs') {
            if (draft.orderBy.trim()) {
                data.order_by = draft.orderBy.trim()
            }
            data.graph_window_seconds = draft.graphWindowSeconds
            data.graph_parallel_queries = draft.graphParallelQueries ?? DEFAULT_GRAPH_PARALLEL_QUERIES
        }
    }

    if (draft.kind === 'kubernetes') {
        data.namespace_label_selector = draft.namespaceLabelSelector
        data.namespace_field_selector = draft.namespaceFieldSelector
        data.pod_label_selector = draft.podLabelSelector
        data.pod_field_selector = draft.podFieldSelector
        data.namespace = draft.namespace
        // Empty means "leave it to the server", which applies the default.
        data.max_streams = draft.maxStreams === '' ? 0 : Number(draft.maxStreams)
    }

    if (draft.rowFilter.trim()) {
        data.row_filter = draft.rowFilter.trim()
    }

    const rules = draft.severityRules
    const hasRules = Boolean(rules && (rules.extract.length > 0 || rules.remap.length > 0))

    return {
        kind: draft.kind,
        type: draft.sourceType,
        scope: isTableKind(draft.kind) && draft.sourceType === 'logs' ? draft.scope : [],
        slug: draft.slug,
        name: draft.name,
        description: draft.description,
        time_column: draft.timeColumn,
        date_column: draft.dateColumn || '',
        severity_column: draft.sourceType === 'generic' ? '' : draft.severityColumn || '',
        severity_rules: hasRules ? rules : null,
        default_chosen_columns: splitColumnList(draft.defaultChosenColumns),
        execute_query_on_open: draft.executeQueryOnOpen,
        columns: draftsToColumns(draft.columns),
        connection: draft.connectionSlug,
        data,
    }
}
