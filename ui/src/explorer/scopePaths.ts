/** Stands for "everything at this level", so a path is always four parts. */
export const ANY = '*'

/**
 * One selected path down the scope: context, namespace, workload, container.
 *
 * Always four parts, even when the lower ones were never chosen -- they hold
 * `*` instead. A fixed shape is what makes the encoding unambiguous.
 */
export interface ScopePath {
    context: string
    namespace: string
    workload: string
    container: string
}

/**
 * Decodes `context:namespace:workload:container`.
 *
 * Parsed from the RIGHT: the three lower parts cannot contain a colon, but a
 * context name can -- `arn:aws:eks:...` is an ordinary kubeconfig entry -- so
 * splitting left to right would tear it apart. Taking the last three segments
 * and leaving the remainder as the context is the only reading that survives.
 */
export function parseScopePath(token: string): ScopePath | null {
    const parts = token.split(':')
    if (parts.length < 4) {
        return null
    }
    const container = parts.pop() as string
    const workload = parts.pop() as string
    const namespace = parts.pop() as string
    return { context: parts.join(':'), namespace, workload, container }
}

export function formatScopePath(path: ScopePath): string {
    return `${path.context}:${path.namespace}:${path.workload}:${path.container}`
}

export function parseScopePaths(raw: string | string[] | undefined): ScopePath[] {
    const tokens = Array.isArray(raw) ? raw : (raw ?? '').split(',')
    return tokens
        .filter(Boolean)
        .map(parseScopePath)
        .filter((path): path is ScopePath => path !== null)
}

export function formatScopePaths(paths: ScopePath[]): string {
    return paths.map(formatScopePath).join(',')
}

/**
 * Ticking a box at one level replaces whatever was chosen below it.
 *
 * Selecting a namespace after having picked two of its workloads has to mean
 * "the whole namespace", not "those two plus the namespace" -- otherwise the
 * broader choice would silently do nothing.
 */
export function toggleScopePath(paths: ScopePath[], target: ScopePath): ScopePath[] {
    const isSame = (path: ScopePath) =>
        path.context === target.context &&
        path.namespace === target.namespace &&
        path.workload === target.workload &&
        path.container === target.container

    if (paths.some(isSame)) {
        return paths.filter((path) => !isSame(path))
    }

    // Drop anything the new path subsumes, then anything that subsumes it:
    // a level can be expressed once, from one direction.
    const subsumes = (broad: ScopePath, narrow: ScopePath) =>
        (broad.context === ANY || broad.context === narrow.context) &&
        (broad.namespace === ANY || broad.namespace === narrow.namespace) &&
        (broad.workload === ANY || broad.workload === narrow.workload) &&
        (broad.container === ANY || broad.container === narrow.container)

    return [...paths.filter((path) => !subsumes(target, path) && !subsumes(path, target)), target]
}

/** Whether a level is ticked: exactly this path, with `*` below it. */
export function isPathSelected(paths: ScopePath[], target: ScopePath): boolean {
    return paths.some(
        (path) =>
            path.context === target.context &&
            path.namespace === target.namespace &&
            path.workload === target.workload &&
            path.container === target.container,
    )
}

/** Whether something narrower than this level is ticked. */
export function isPathPartial(paths: ScopePath[], target: ScopePath): boolean {
    if (isPathSelected(paths, target)) {
        return false
    }
    const under = (want: string, has: string) => want === ANY || want === has
    return paths.some(
        (path) =>
            under(target.context, path.context) &&
            under(target.namespace, path.namespace) &&
            under(target.workload, path.workload) &&
            under(target.container, path.container),
    )
}
