import { http, type UIResponse } from './http'

/** The pool of connections that the replica which answered holds for one connection. */
export interface PoolStatus {
    open: boolean
    in_use: number
    idle: number
    max_open: number
    /** Queries of this replica that hold the pool now. */
    queries: number
    last_used_at: string | null
    last_error: string
    last_error_at: string | null
}

export interface StatusItem {
    label: string
    value: string
    note?: string
    warn?: boolean
}

/** One chart over time. A point with no data is null, not zero. */
export interface StatusChart {
    key: string
    title: string
    /** Milliseconds. */
    timestamps: number[]
    series: { name: string; data: (number | null)[] }[]
    /** The series are parts of one whole: they stack, and their sum is a number worth showing. */
    stacked?: boolean
}

/** One group of facts read from the database itself. A block that failed carries `error` and no items. */
export interface StatusBlock {
    key: string
    title: string
    items: StatusItem[]
    charts?: StatusChart[]
    error?: string
}

export interface ObjectStatus {
    kind: string
    /** The host name of the Telescope replica that answered. */
    replica: string
    /** null for a kind that keeps no pool (Docker, Kubernetes). */
    pool: PoolStatus | null
    /** Counted in Postgres, so it is the number for all replicas. */
    running_queries: number
    /** The limit of queries at one time of this object, null when it has none. */
    max_concurrent: number | null
    /** For a source whose connection has a limit of its own: the load of that connection. */
    connection?: { running_queries: number; max_concurrent: number }
    blocks: StatusBlock[]
}

export function getConnectionStatus(slug: string, signal?: AbortSignal): Promise<UIResponse<ObjectStatus>> {
    return http.get<ObjectStatus>(`/ui/v1/connections/${slug}/status`, signal)
}

export function getSourceStatus(slug: string, signal?: AbortSignal): Promise<UIResponse<ObjectStatus>> {
    return http.get<ObjectStatus>(`/ui/v1/sources/${slug}/status`, signal)
}
