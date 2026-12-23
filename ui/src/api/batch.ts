import type { UIResponse } from './http'

export interface BatchResult {
    done: number
    total: number
    last: UIResponse<unknown> | null
}

/**
 * Sends one request per item, in order, and stops at the first that did not
 * go through: a refusal, a failed validation, or a change the person declined.
 * What went through before it stays done, so `done` says how many did.
 */
export async function oneByOne<T>(
    items: readonly T[],
    call: (item: T) => Promise<UIResponse<unknown>>,
): Promise<BatchResult> {
    let done = 0
    let last: UIResponse<unknown> | null = null
    for (const item of items) {
        last = await call(item)
        if (!last.result || !last.validation.result) {
            break
        }
        done++
    }
    return { done, total: items.length, last }
}

/** True when some of the batch went through and some did not. */
export function partial(batch: BatchResult): boolean {
    return batch.done > 0 && batch.done < batch.total
}
