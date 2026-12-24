// localStorage access THROWS SecurityError (rather than returning null) when
// storage is blocked -- Safari with site data disabled, partitioned third-party
// contexts, some enterprise policies, sandboxed iframes. Both call sites read
// during render, inside useState initialisers, so an unguarded throw takes down
// the whole app before first paint.

export function readStorage(key: string): string | null {
    try {
        return localStorage.getItem(key)
    } catch {
        return null
    }
}

export function writeStorage(key: string, value: string): void {
    try {
        localStorage.setItem(key, value)
    } catch {
        // Quota exceeded or storage denied. The preference simply does not
        // persist; it must not break the interaction that set it.
    }
}

export function removeStorage(key: string): void {
    try {
        localStorage.removeItem(key)
    } catch {
        // Storage denied: there was nothing to remove.
    }
}
