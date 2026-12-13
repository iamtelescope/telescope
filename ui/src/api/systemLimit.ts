/**
 * A request the server refused because the caller is over a system guardrail:
 * the `data.limit` of the envelope, with `kind: "system"`. Every /ui/v1 route
 * can answer with it, so it is handled once, in `http.ts`, and not by each
 * caller.
 */
export interface SystemLimitRefusal {
    counter: 'api_rate_per_user' | 'mcp_rate_per_user'
    limit: number
    period_ms: number
    retry_after_ms: number
    /** The server's sentence: which limit, and when to retry. */
    message: string
}

/** Reads the refusal out of a failed envelope, or null when it failed for another reason. */
export function systemLimitOf(data: unknown, errors: readonly string[]): SystemLimitRefusal | null {
    if (typeof data !== 'object' || data === null) {
        return null
    }
    const limit = (data as { limit?: unknown }).limit
    if (typeof limit !== 'object' || limit === null) {
        return null
    }
    const l = limit as Record<string, unknown>
    if (l.kind !== 'system') {
        return null
    }
    return {
        counter: l.counter === 'mcp_rate_per_user' ? 'mcp_rate_per_user' : 'api_rate_per_user',
        limit: typeof l.limit === 'number' ? l.limit : 0,
        period_ms: typeof l.period_ms === 'number' ? l.period_ms : 0,
        retry_after_ms: typeof l.retry_after_ms === 'number' ? l.retry_after_ms : 0,
        message: errors[0] ?? 'Rate limit reached.',
    }
}

type Listener = (refusal: SystemLimitRefusal) => void

/**
 * Lets one notice through and holds the rest back until it is dismissed. A
 * page over the limit has every request refused, the polls included: without
 * this each of them would add its own notice.
 */
export function createSystemLimitGate() {
    let listener: Listener | null = null
    let open = false
    return {
        /** The one place that shows the notice. Returns the unsubscribe. */
        subscribe(next: Listener): () => void {
            listener = next
            return () => {
                if (listener === next) {
                    listener = null
                    open = false
                }
            }
        },
        report(refusal: SystemLimitRefusal): void {
            if (open || !listener) {
                return
            }
            open = true
            listener(refusal)
        },
        /** The notice is gone: the next refusal shows a new one. */
        dismissed(): void {
            open = false
        },
    }
}

export const systemLimitGate = createSystemLimitGate()
