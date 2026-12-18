import { fetchGraphData, type GraphParams, type GraphResult, type SentQuery } from '@/api/explorer'

export interface GraphWindow {
    from: number
    to: number
}

export type WindowStatus = 'pending' | 'running' | 'done' | 'failed'

export interface WindowState extends GraphWindow {
    status: WindowStatus
    /** How long the count took, once it ended. */
    tookMs?: number
    rows?: number
    /** Why it failed. A window that is retried keeps it until the new answer. */
    error?: string
    queries?: SentQuery[]
    /** The counts of this window alone, once it is done. */
    part?: GraphResult
}

export interface WindowedGraph {
    graph: GraphResult
    /** Newest first. */
    windows: WindowState[]
    elapsedMs: number
    running: boolean
    error: string
}

const GROWTH = 3
const MAX_SHARE = 8

/**
 * Newest first. A range up to `first` is one window. A longer one starts with
 * `first`, and the windows grow, but none is longer than an eighth of the
 * range: the graph reads all of it, and without the cap the last window would
 * hold two thirds.
 */
export function graphWindows(from: number, to: number, first: number): GraphWindow[] {
    const cap = Math.max(first, Math.ceil((to - from) / MAX_SHARE))
    const out: GraphWindow[] = []
    let end = to
    let size = first
    while (end > from) {
        const start = Math.max(from, end - size)
        out.push({ from: start, to: end })
        end = start
        size = Math.min(size * GROWTH, cap)
    }
    return out
}

/** Sums the windows by interval: the edge of a window can cut an interval in two. */
export function mergeGraphs(parts: GraphResult[], from: number, to: number): GraphResult {
    const counts = new Map<string, Map<number, number>>()
    const times = new Set([from, to])
    let total = 0
    for (const part of parts) {
        total += part.total
        for (const [name, values] of Object.entries(part.data)) {
            const series = counts.get(name) ?? new Map<number, number>()
            counts.set(name, series)
            values.forEach((value, i) => {
                if (value > 0) {
                    const time = part.timestamps[i]
                    times.add(time)
                    series.set(time, (series.get(time) ?? 0) + value)
                }
            })
        }
    }
    const timestamps = [...times].sort((a, b) => a - b)
    const data: Record<string, number[]> = {}
    for (const [name, series] of counts) {
        if (series.size === 0) {
            continue
        }
        data[name] = timestamps.map((time) => series.get(time) ?? 0)
    }
    return { timestamps, data, total }
}

export function hasCounted(graph: WindowedGraph): boolean {
    return graph.windows.some(({ status }) => status === 'done')
}

/** The spans without a count, neighbours joined. `windows` is newest first. */
export function uncountedSpans(windows: WindowState[]): [number, number][] {
    const out: [number, number][] = []
    for (const window of windows) {
        if (window.status === 'done') {
            continue
        }
        const last = out[out.length - 1]
        if (last && last[0] === window.to) {
            last[0] = window.from
        } else {
            out.push([window.from, window.to])
        }
    }
    return out
}

/**
 * The new graph, with the bars of the previous run in the spans that are not
 * counted yet. An interval that starts in such a span is taken whole from the
 * previous run, so a half-counted one is never added to the old count.
 */
export function withPrevious(
    graph: GraphResult,
    previous: GraphResult,
    uncounted: [number, number][],
    from: number,
    to: number,
): GraphResult {
    const isUncounted = (time: number) => uncounted.some(([start, end]) => time >= start && time < end)
    const only = (part: GraphResult, keep: (time: number) => boolean): GraphResult => ({
        ...part,
        data: Object.fromEntries(
            Object.entries(part.data).map(([name, values]) => [
                name,
                values.map((value, i) => (keep(part.timestamps[i]) ? value : 0)),
            ]),
        ),
    })
    const merged = mergeGraphs([only(graph, (time) => !isUncounted(time)), only(previous, isUncounted)], from, to)
    return { ...merged, total: graph.total }
}

/** What one run asks for. A retry sends the same, whatever the controls say by then. */
export interface GraphRequest {
    slug: string
    params: GraphParams
    from: number
    to: number
    parallel: number
}

export async function loadWindowedGraph(
    request: GraphRequest,
    firstWindow: number,
    signal: AbortSignal,
    onProgress: (graph: WindowedGraph) => void,
): Promise<void> {
    const windows = graphWindows(request.from, request.to, firstWindow).map(
        (window): WindowState => ({ ...window, status: 'pending' }),
    )
    await countWindows(request, windows, 0, signal, onProgress)
}

/**
 * Counts one failed window again. If it is counted now, the windows that the
 * failure kept from starting follow; if not, nothing else is sent.
 */
export async function retryWindow(
    request: GraphRequest,
    graph: WindowedGraph,
    index: number,
    signal: AbortSignal,
    onProgress: (graph: WindowedGraph) => void,
): Promise<void> {
    const windows = graph.windows.map((window) => ({ ...window }))
    await countWindows(request, windows, graph.elapsedMs, signal, onProgress, windows[index])
}

/**
 * Counts the pending windows, at most `parallel` at a time, and reports after
 * each change. A failure starts no more windows; the ones in flight still
 * finish. `first` is counted alone, before the others.
 */
async function countWindows(
    { slug, params, from, to, parallel }: GraphRequest,
    windows: WindowState[],
    elapsedBefore: number,
    signal: AbortSignal,
    onProgress: (graph: WindowedGraph) => void,
    first?: WindowState,
): Promise<void> {
    const began = performance.now()
    const queue = windows.filter(({ status }) => status === 'pending')
    const merge = () =>
        mergeGraphs(
            windows.flatMap(({ part }) => part ?? []),
            from,
            to,
        )
    let graph = merge()
    let stopped = false
    let next = 0

    const report = () =>
        onProgress({
            graph,
            windows: windows.map((window) => ({ ...window })),
            elapsedMs: elapsedBefore + performance.now() - began,
            running: windows.some(({ status }) => status === 'running') || (!stopped && next < queue.length),
            error: windows.find(({ status }) => status === 'failed')?.error ?? '',
        })

    const count = async (window: WindowState) => {
        window.status = 'running'
        window.tookMs = undefined
        window.queries = undefined
        report()
        const started = performance.now()
        const response = await fetchGraphData(
            slug,
            { ...params, from: window.from, to: window.to, step_from: from, step_to: to },
            signal,
        )
        if (response.aborted || signal.aborted) {
            return
        }
        window.tookMs = performance.now() - started
        window.queries = response.data?.queries
        let problem = ''
        if (!response.result) {
            problem = response.errors.join('; ') || 'Request failed'
        } else if (!response.validation.result) {
            const fields = Object.entries(response.validation.fields).map(([name, text]) => `${name}: ${text}`)
            problem = [...response.validation.non_field, ...fields].join('; ') || 'invalid parameters given'
        }
        if (problem) {
            window.status = 'failed'
            window.error = problem
            stopped = true
        } else {
            window.status = 'done'
            window.error = undefined
            if (response.data) {
                window.part = response.data
                window.rows = response.data.total
                graph = merge()
            }
        }
        report()
    }

    const worker = async () => {
        while (next < queue.length && !stopped && !signal.aborted) {
            await count(queue[next++])
        }
    }
    if (first) {
        await count(first)
    }
    await Promise.all(Array.from({ length: parallel }, worker))
}

/** The run as a cancel leaves it: a window in flight was not counted, and a retried one is failed again. */
export function cancelled(graph: WindowedGraph): WindowedGraph {
    return {
        ...graph,
        running: false,
        windows: graph.windows.map((window) =>
            window.status === 'running' ? { ...window, status: window.error ? 'failed' : 'pending' } : window,
        ),
    }
}
