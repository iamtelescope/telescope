import { useEffect, useRef } from 'react'

/**
 * An effect that owns a request.
 *
 * The obvious shape -- build an AbortController, fire the request, abort in the
 * cleanup -- fetches twice in development. StrictMode mounts every component,
 * runs its cleanups, and mounts it again, so the first request is cancelled and
 * the second mount issues the same one: a row of "(canceled)" entries on every
 * page open, and a request the server answered for nothing.
 *
 * This runs the effect only when its dependencies have genuinely changed,
 * aborting the previous request at that point rather than on every cleanup.
 * StrictMode's remount arrives with the same dependencies and is skipped, and
 * because it keeps state and refs, the response still lands on a live component.
 *
 * The trade: a request outlives the unmount of the component that made it, up to
 * one response body that nothing reads. A request that has been SUPERSEDED --
 * another source, another page of the same list -- is still aborted, which is
 * what keeps a slow stale response from overwriting a newer one.
 */
export function useAbortableEffect(effect: (signal: AbortSignal) => void, deps: unknown[]): void {
    const previousDeps = useRef<unknown[] | null>(null)
    const controller = useRef<AbortController | null>(null)
    // Read at fire time, so the effect closure is never stale even though it is
    // not itself a dependency.
    const latest = useRef(effect)
    latest.current = effect

    useEffect(() => {
        if (previousDeps.current !== null && sameDeps(previousDeps.current, deps)) {
            return
        }
        previousDeps.current = deps

        controller.current?.abort()
        const ac = new AbortController()
        controller.current = ac
        latest.current(ac.signal)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, deps)
}

function sameDeps(a: unknown[], b: unknown[]): boolean {
    return a.length === b.length && a.every((value, index) => Object.is(value, b[index]))
}
