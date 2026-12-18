import type { ReadWindow } from '@/api/explorer'
import type { FacetsCount } from './windowedFacets'
import type { WindowedGraph, WindowState } from './windowedGraph'
import { formatCount, formatTook } from './windowText'

/** One run as the diagnostics show it, of the logs or of the graph. */
export interface DiagnosedRun {
    windows: WindowState[]
    elapsedMs: number
    rows: number
    running: boolean
}

/** The run in a few words, once it has ended: 4 queries, 1.2 s. Queries that did not start are not in it. */
export function runSummary(run: DiagnosedRun | null): string {
    const sent = run?.windows.filter(({ status }) => status !== 'pending') ?? []
    if (!run || run.running || sent.length === 0) {
        return ''
    }
    const failed = sent.filter(({ status }) => status === 'failed').length
    const queries = `${formatCount(sent.length)} ${sent.length === 1 ? 'query' : 'queries'}`
    return `${queries}, ${failed > 0 ? `${formatCount(failed)} failed` : formatTook(run.elapsedMs)}`
}

export function graphRun(graph: WindowedGraph | null): DiagnosedRun | null {
    return (
        graph && {
            windows: graph.windows,
            elapsedMs: graph.elapsedMs,
            rows: graph.graph.total,
            running: graph.running,
        }
    )
}

/** The server counts the facets from the newest part back, and may stop before the last. */
export function facetsRun(count: FacetsCount | null): DiagnosedRun | null {
    return (
        count && {
            windows: count.windows,
            elapsedMs: count.elapsedMs,
            rows: count.windows.reduce((sum, { status, rows }) => sum + (status === 'done' ? (rows ?? 0) : 0), 0),
            running: count.running,
        }
    )
}

/** The server reads the windows of the logs in one request, so they all come at its end. */
export function logsRun(windows: ReadWindow[] | undefined, elapsedMs: number): DiagnosedRun | null {
    if (!windows?.length) {
        return null
    }
    return {
        windows: windows.map(({ from, to, took_ms, rows, failed, queries }) => ({
            from,
            to,
            status: failed ? 'failed' : 'done',
            tookMs: took_ms,
            rows: failed ? undefined : rows,
            queries,
        })),
        elapsedMs,
        rows: windows.reduce((sum, { rows }) => sum + rows, 0),
        running: false,
    }
}
