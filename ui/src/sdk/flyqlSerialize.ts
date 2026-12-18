/**
 * Turning a value back INTO FlyQL text, for the row drawer's = / != buttons.
 * A key is built with flyql's own formatKey; flyql has no builder for a value.
 *
 * A value keeps its backslashes as they are: flyql does not unescape them in a
 * value, so doubling one would add a character the user never filtered on.
 */

export const flyqlNull = Symbol('flyql null')

/**
 * The right-hand side of an expression, always quoted.
 *
 * Backslashes are deliberately left alone — see the module note. One case
 * cannot be represented at all: flyql decides a closing quote is escaped by
 * looking at the single preceding character, so a value ending in a backslash
 * always reads as an unterminated string. Such a value is filtered on its
 * longest representable prefix rather than emitting a query that cannot parse.
 */
export function flyqlValue(value: unknown): string {
    if (value === flyqlNull) {
        return 'null'
    }
    if (typeof value === 'number' || typeof value === 'bigint' || typeof value === 'boolean') {
        return String(value)
    }
    if (value === null || value === undefined) {
        return '""'
    }
    const text = String(value).replace(/\\+$/, '')
    return `"${text.replace(/"/g, '\\"')}"`
}
