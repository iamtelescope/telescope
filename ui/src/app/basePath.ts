/**
 * The URL prefix Telescope is served under, '' when it is at the root.
 *
 * Injected into index.html by the Go server at request time, not baked in at
 * build time: Vite's `base` is a build constant, and Telescope ships one
 * prebuilt bundle embedded in the binary, so the prefix can only arrive at
 * runtime. See server/internal/web/ui/handler.go:injectBase.
 *
 * Read once at module load. The value cannot change while the page is open,
 * and re-reading it per call would only invite the two consumers — the router's
 * basename and the fetch client — to disagree.
 */
declare global {
    interface Window {
        __TELESCOPE_BASE__?: string
    }
}

function read(): string {
    const raw = typeof window === 'undefined' ? '' : (window.__TELESCOPE_BASE__ ?? '')
    if (!raw || raw === '/') {
        return ''
    }
    // Normalised defensively rather than trusted: a hand-edited index.html or a
    // stale injection should degrade to the root, never produce '//host' URLs.
    const trimmed = raw.replace(/\/+$/, '')
    if (!trimmed.startsWith('/') || trimmed.startsWith('//')) {
        return ''
    }
    return trimmed
}

export const BASE_PATH = read()

/** Prefixes a rooted, server-relative path for use in fetch() or an href. */
export function withBase(path: string): string {
    if (!BASE_PATH) {
        return path
    }
    return path.startsWith('/') ? BASE_PATH + path : `${BASE_PATH}/${path}`
}
