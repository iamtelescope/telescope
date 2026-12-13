import type { StreamsSummary } from './useStreamsSummary'

/**
 * Above this many pods the query stops being a spot check and the reading turns
 * warning-coloured. The threshold is on pods because that is what people reason
 * about, but the cost is quoted in streams: Kubernetes serves logs one stream
 * per container and has no batch endpoint, so the stream count is literally the
 * number of requests a run will make.
 */
const podWarnThreshold = 10

export function isNoisyMatch(result: StreamsSummary | null): boolean {
    return (result?.pods ?? 0) > podWarnThreshold
}

/** Over the source's ceiling, so the query will be refused rather than run. */
export function exceedsLimit(result: StreamsSummary | null, limit: number): boolean {
    return limit > 0 && (result?.streams ?? 0) > limit
}

/** What the scope resolves to, in the one wording every reading of it uses. */
export function formatMatch(result: StreamsSummary | null): string {
    if (!result) {
        return 'matching…'
    }
    return `${plural(result.pods, 'pod')} · ${plural(result.streams, 'stream')}`
}

/** The streams count on its own -- what predicts the cost of a run. */
export function formatStreams(result: StreamsSummary | null): string {
    return result ? plural(result.streams, 'stream') : '…'
}

/**
 * Why this selection deserves a second look, or '' when it does not.
 *
 * Only shown when there is something to say: a warning that is always on the
 * screen is read as decoration, and then the one time it matters it is not
 * read at all.
 */
export function matchWarning(result: StreamsSummary | null, error: string, limit: number): string {
    if (error) {
        return error
    }
    if (!result) {
        return ''
    }
    // Said before Execute rather than after: the server refuses this, and
    // finding that out from a failed run is the worst time to learn it. The
    // count here is of the scope alone; a condition on a container column in
    // the query can still bring a run under the limit.
    if (exceedsLimit(result, limit)) {
        return `${plural(result.streams, 'container')} - above this source's limit of ${limit}, unless the query narrows them`
    }
    if (!isNoisyMatch(result)) {
        return ''
    }
    // Containers rather than streams, and connections rather than requests:
    // Kubernetes has no batch log endpoint, so a run holds one streaming
    // connection per container for as long as it reads.
    return `${plural(result.pods, 'pod')}, ${plural(result.streams, 'container')} - one connection each`
}

function plural(count: number, noun: string): string {
    return `${count} ${noun}${count === 1 ? '' : 's'}`
}
