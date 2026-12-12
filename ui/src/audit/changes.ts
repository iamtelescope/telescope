/**
 * One changed field of an audit record, flattened from the nested form the
 * server stores (`{"columns": {"level": {"type": {"old": ..., "new": ...}}}}`).
 */
export interface ChangeRow {
    path: string
    old?: unknown
    new?: unknown
    /** A secret, or a value too large to keep: what is known instead of the value. */
    note?: string
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

function isLeaf(v: Record<string, unknown>): boolean {
    const keys = Object.keys(v)
    if (keys.length === 0) {
        return false
    }
    return keys.every((k) => k === 'old' || k === 'new') || 'changed' in v || 'set' in v || 'truncated' in v
}

function note(v: Record<string, unknown>): string | undefined {
    if (v.truncated) {
        return `too large to keep (${v.size} bytes)`
    }
    if (v.changed) {
        return 'secret changed'
    }
    if (v.set === true) {
        return 'secret set'
    }
    if (v.set === false) {
        return 'secret removed'
    }
    return undefined
}

function leafRow(path: string, v: Record<string, unknown>): ChangeRow {
    const row: ChangeRow = { path }
    const own = note(v)
    if (own) {
        row.note = own
    }
    for (const side of ['old', 'new'] as const) {
        if (!(side in v)) {
            continue
        }
        const value = v[side]
        const sideNote = isObject(value) ? note(value) : undefined
        if (sideNote) {
            row.note = sideNote
        } else {
            row[side] = value
        }
    }
    return row
}

/** Depth-first, in key order; a field present on one side only has only `old` or only `new`. */
export function flattenChanges(changes: Record<string, unknown> | null | undefined): ChangeRow[] {
    const out: ChangeRow[] = []
    const walk = (value: unknown, path: string[]) => {
        if (!isObject(value)) {
            return
        }
        if (path.length > 0 && isLeaf(value)) {
            out.push(leafRow(path.join('.'), value))
            return
        }
        for (const key of Object.keys(value)) {
            walk(value[key], [...path, key])
        }
    }
    walk(changes, [])
    return out
}

/** A value as it reads in a cell: strings as they are, everything else as JSON. */
export function displayValue(value: unknown): string {
    if (value === undefined) {
        return ''
    }
    if (typeof value === 'string') {
        return value
    }
    return JSON.stringify(value)
}
