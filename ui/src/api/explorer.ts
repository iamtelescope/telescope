import { http, type UIResponse } from './http'

/** The time envelope every row carries, independent of the source's columns. */
export interface RowTime {
    unixtime: number
    datetime: string
    /** Zero-padded string, e.g. "004213" — kept as text so leading zeros survive. */
    microseconds: string
}

export interface LogRow {
    time: RowTime
    severity: string
    data: Record<string, unknown>
}

/** A column as the server resolved it from the columns expression. */
export interface ParsedColumn {
    name: string
    root_name: string
    type: string
    jsonstring: boolean
    display_name: string
    transformers: PipelineStep[]
    renderers: PipelineStep[]
    /** Pre-split and unquoted path, e.g. ['labels', 'app.kubernetes.io/name']. */
    segments: string[]
    is_segmented: boolean
}

export interface PipelineStep {
    name: string
    arguments: unknown[]
}

/** One part of the time range that the server read for the rows, newest first. */
export interface ReadWindow {
    from: number
    to: number
    took_ms: number
    rows: number
    failed: boolean
    /** Only with `view_request_diagnostics` on the source. */
    queries?: SentQuery[]
}

/** What is missing from the rows of an answer, and why. */
export interface ReadWarning {
    code: string
    message: string
}

/** One page of rows, newest first. The rows of one time are never split between two pages. */
export interface DataPage {
    columns: ParsedColumn[]
    rows: LogRow[]
    warnings: ReadWarning[]
    /** Why the read ended before it had all the rows asked for; empty when it did not. */
    stopped: string
    /** Where the next, older rows start; empty when the range has no more. */
    next_page_token: string
}

export interface DataResult extends DataPage {
    message: string | null
    /** ClickHouse only. A failed request carries them too. */
    windows?: ReadWindow[]
    /** The facets of these rows alone, when `row_facets` was sent: a column whose values cannot be named is left out. */
    facets?: FacetsResult
}

/** A query that the server sent to the database. */
export interface SentQuery {
    id: string
    sql: string
}

export interface GraphResult {
    timestamps: number[]
    data: Record<string, number[]>
    total: number
    /** Only with `view_request_diagnostics` on the source. A failed request carries them too. */
    queries?: SentQuery[]
}

/**
 * The combined endpoint returns the data fields FLAT alongside the graph —
 * `{columns, rows, message, warnings, next_page_token, graph}` — rather than nesting the data half. See
 * DataAndGraphResult in server/internal/domain/datasources/datasource.go.
 */
export interface DataAndGraphResult extends DataResult {
    graph: GraphResult
    /** Only when the source has facet columns. */
    facets?: FacetsResult
}

/** One value of a facet column; `value` null is a row without the column. */
export interface FacetValueResult {
    value: string | null
    count: number
    /** Rows left under the values selected in the panel; only when `narrow_query` was sent. */
    narrowed?: number
    /** Set in the browser, never sent: the value was not on screen before this answer. */
    fresh?: boolean
}

export interface FacetColumnResult {
    /** The key of a Map column that the values are of: such a column has one result for each key. */
    key?: string
    name: string
    /** Most rows first. */
    values: FacetValueResult[]
    /** Rows whose value is not in `values`. */
    other: number
    /** The column has more values than the server returned. */
    truncated: boolean
    narrowed_other?: number
    /** Set in the browser, never sent: the facet was not on screen before this answer. */
    fresh?: boolean
}

export interface FacetsResult {
    total: number
    columns: FacetColumnResult[]
    /** The Map columns with more keys than `columns` holds. */
    more_keys?: string[]
}

export interface FacetsParams {
    from: number | string
    to: number | string
    context_columns: Record<string, unknown>
    query?: string
    raw_query?: string
    /** The values selected in the panel: counted apart, the values and their order follow `query` alone. */
    narrow_query?: string
    /** All the facet columns of the source when left out. */
    facet_columns?: string[]
    /** One key of a Map column; `facet_columns` then has that column alone. */
    facet_key?: string
    facet_limit?: number
    /** Only the values with this text in them. */
    facet_search?: string
    /** `like`: `facet_search` is a pattern for the whole value, with `%` and `_`. */
    facet_search_mode?: 'contains' | 'like'
    /**
     * The server counts back from `to` part by part and stops at its time
     * budget: the answer says how far it went.
     */
    facet_windows?: boolean
    /** With `facet_windows`: the first part goes back to this time, in millis. */
    facet_anchor?: number
}

/** `from` and `to` are the range the counts are of, in millis: a relative one as the server resolved it. */
export interface FacetsResponse {
    facets: FacetsResult
    from: number
    to: number
    /** The start of the range that was asked for: later than it, `from` says where a count in parts stopped. */
    range_from: number
    /** With `facet_windows`: why the count stopped before the budget, when a part failed after the first. */
    stopped?: string
    /** With `facet_windows`: the parts, newest first. A failed request carries them too. */
    windows?: ReadWindow[]
    /** Only with `view_request_diagnostics` on the source. A failed request carries them too. */
    queries?: SentQuery[]
}

export function fetchFacets(
    slug: string,
    params: FacetsParams,
    signal?: AbortSignal,
): Promise<UIResponse<FacetsResponse>> {
    return http.post<FacetsResponse>(`/ui/v1/sources/${encodeURIComponent(slug)}/facets`, params, signal)
}

/** What the controls send; `from`/`to` are millis or relative like `now-5m`. */
export interface DataParams {
    columns: string
    limit: number
    from: number | string
    to: number | string
    context_columns: Record<string, unknown>
    query?: string
    raw_query?: string
    /** The answer carries the facets of its rows too. */
    row_facets?: boolean
}

export interface GraphParams {
    from: number | string
    to: number | string
    group_by: string
    context_columns: Record<string, unknown>
    query?: string
    raw_query?: string
    /** The whole range of the graph, when the request asks for one window of it. */
    step_from?: number
    step_to?: number
}

export function fetchData(slug: string, params: DataParams, signal?: AbortSignal): Promise<UIResponse<DataResult>> {
    return http.post<DataResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/data`, params, signal)
}

export interface DataNextParams extends DataParams {
    page_token: string
    page_size: number
}

/**
 * The rows older than the ones a token was given with. The query in `params` is
 * the one that ran: the server refuses a token of another. The time range comes
 * from the token.
 */
export function fetchDataNext(
    slug: string,
    params: DataNextParams,
    signal?: AbortSignal,
): Promise<UIResponse<DataPage>> {
    return http.post<DataPage>(`/ui/v1/sources/${encodeURIComponent(slug)}/data/next`, params, signal)
}

export function fetchGraphData(
    slug: string,
    params: GraphParams,
    signal?: AbortSignal,
): Promise<UIResponse<GraphResult>> {
    return http.post<GraphResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/graph-data`, params, signal)
}

/**
 * Docker and Kubernetes stream once and derive the histogram from the same
 * pass, so they take a single combined request rather than two.
 */
export function fetchDataAndGraph(
    slug: string,
    params: DataParams & { group_by: string },
    signal?: AbortSignal,
): Promise<UIResponse<DataAndGraphResult>> {
    return http.post<DataAndGraphResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/data-and-graph`, params, signal)
}

export const isCombinedMode = (kind: string) => kind === 'docker' || kind === 'kubernetes'

/** One Docker container the source can be narrowed to. */
export interface ContainerEntry {
    name: string
    status: string
}

/**
 * What a source can be scoped by before the query runs — Docker returns its
 * containers, Kubernetes only its collection status, because what it contains
 * is browsed through the scope panel. The shape is per kind, so it stays loose
 * here and is narrowed by whichever selector reads it.
 */
export interface ContextColumnsData {
    containers?: ContainerEntry[]
    /** Kubernetes only: how far background metadata collection has got. */
    metadata?: MetadataStatus
    [key: string]: unknown
}

/** A context the poller could not reach, with the reason. */
export interface ContextIssue {
    context: string
    error: string
}

/**
 * Kubernetes sources are served from metadata collected in the background, so
 * they are unusable until that first collection lands. This says whether it
 * has, and what is holding it up.
 */
export interface MetadataStatus {
    /** Every selected context has been collected at least once. */
    ready: boolean
    /**
     * False when nothing collects for this source — connection preview, where
     * the live path still applies. Do not show a collecting state then.
     */
    collected: boolean
    total_contexts: number
    ready_contexts: number
    /** Capped at 20; `pending_total` is the true count. */
    pending: string[]
    pending_total: number
    /** Capped at 20; `failed_total` is the true count. */
    failed: ContextIssue[]
    failed_total: number
    /**
     * Whether anything is collecting this source, read from the collector's
     * lease rather than from configuration — a setting says where collection is
     * SUPPOSED to happen, which stops being true the moment the process dies.
     *
     * `running` — a live collector; `stale` — its lease expired without being
     * renewed; `absent` — nothing has ever claimed this source; `unknown` — the
     * lease could not be read, which is not the same as nothing collecting and
     * must not be presented as either answer.
     */
    collector: 'running' | 'stale' | 'absent' | 'unknown'
    /** When the collector last reported in; absent when there has never been one. */
    collector_seen_at?: string
}

/** How a Kubernetes query is narrowed before it runs. */
export interface KubernetesPodParams {
    /** Selected `context:namespace:workload:container` paths. */
    scope: string[]
    /** FlyQL over the stream's own fields, applied on top of the scope. */
    containers_flyql_filter: string
}

/** One (context, namespace, workload) that exists, with what it costs. */
export interface ScopeRow {
    context: string
    namespace: string
    workload_kind?: string
    workload_name?: string
    pods: number
    /** One apiserver request each -- this is the number that predicts cost. */
    containers: number
    /** Distinct container names in this combination. */
    container_names?: string[]
}

export interface ScopeTree {
    rows: ScopeRow[]
    /** The cap was reached, so the tree is not the whole picture. */
    truncated: boolean
}

/**
 * Everything the current context/namespace scope contains, flat. The browser
 * nests it client-side, which is what lets the tree be re-pivoted -- grouped by
 * workload first instead of context -- without another round trip.
 */
export function fetchScopeTree(
    slug: string,
    params: KubernetesPodParams,
    signal?: AbortSignal,
): Promise<UIResponse<ScopeTree>> {
    return http.post<ScopeTree>(
        `/ui/v1/sources/${encodeURIComponent(slug)}/context-column-data`,
        { column: 'scope', params },
        signal,
    )
}

/** One addressable log stream: the unit the Kubernetes log API serves. */
export interface StreamRow {
    context: string
    namespace: string
    /** Empty for a pod with no controller. */
    workload: string
    pod: string
    container: string
    /** The pod's own, repeated on each of its streams. */
    labels: Record<string, string>
    annotations: Record<string, string>
}

/** One page of streams. `total` counts the whole match, not the page. */
export interface StreamsPage {
    items: StreamRow[]
    total: number
    pods: number
    offset: number
    limit: number
}

/**
 * One page of what the current scope resolves to.
 *
 * Paged on the server: a broad selection names hundreds of thousands of
 * streams, and the row a pod contributes cannot be summarised away -- the
 * point of the list is the individual names.
 */
export function fetchScopeStreams(
    slug: string,
    params: KubernetesPodParams,
    offset: number,
    limit: number,
    signal?: AbortSignal,
): Promise<UIResponse<StreamsPage>> {
    return http.post<StreamsPage>(
        `/ui/v1/sources/${encodeURIComponent(slug)}/context-column-data`,
        { column: 'streams', params, offset, limit },
        signal,
    )
}

export function fetchContextColumnsData(slug: string, signal?: AbortSignal): Promise<UIResponse<ContextColumnsData>> {
    return http.get<ContextColumnsData>(`/ui/v1/sources/${encodeURIComponent(slug)}/context-columns-data`, signal)
}

/** Distinct values for a column, sampled over the current time range. */
export interface AutocompleteResult {
    items: string[]
    /** The sample hit the server's cap, so `items` is not exhaustive. */
    incomplete: boolean
}

export interface AutocompleteParams {
    context_columns?: Record<string, string>
    column: string
    /** What has been typed so far, as a prefix filter. */
    value: string
    from: string | number
    to: string | number
}

export function fetchAutocomplete(
    slug: string,
    params: AutocompleteParams,
    signal?: AbortSignal,
): Promise<UIResponse<AutocompleteResult>> {
    return http.post<AutocompleteResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/autocomplete`, params, signal)
}

export interface ScopeValuesResult {
    items: string[]
    /** Values that match, read or not. */
    total: number
}

export function fetchScopeValues(
    slug: string,
    params: { field: string; search: string; selected: Record<string, string> },
    signal?: AbortSignal,
): Promise<UIResponse<ScopeValuesResult>> {
    return http.post<ScopeValuesResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/scope-values`, params, signal)
}

/** One key found inside a JSON column at the requested depth. */
export interface JSONKeyEntry {
    name: string
    type: string
    has_children: boolean
}

export interface JSONKeysResult {
    keys: JSONKeyEntry[]
}

export interface JSONKeysParams {
    context_columns?: Record<string, string>
    column: string
    /** Path walked so far inside the column, e.g. ['labels']. */
    segments: string[]
    from: string | number
    to: string | number
}

export function fetchJSONKeys(
    slug: string,
    params: JSONKeysParams,
    signal?: AbortSignal,
): Promise<UIResponse<JSONKeysResult>> {
    return http.post<JSONKeysResult>(`/ui/v1/sources/${encodeURIComponent(slug)}/json-keys`, params, signal)
}
