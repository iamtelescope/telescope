import { parse } from 'flyql'
import { Evaluator, Record as FlyqlRecord } from 'flyql/matcher'

import type { ListedContext, MatchedContext } from '@/api/connections'
import { flyqlValue } from '@/sdk/flyqlSerialize'

export type FilterOutcome =
    | { state: 'done'; matched: Set<string> }
    /** The text is not a filter yet. */
    | { state: 'invalid' }
    /** Only the server can tell, see `evaluateContextFilter`. */
    | { state: 'server' }

interface FilterNode {
    boolOperator?: string
    negated?: boolean
    left?: FilterNode | null
    right?: FilterNode | null
    expression?: { operator?: string } | null
}

function usesRegex(node: FilterNode | null | undefined): boolean {
    if (!node) {
        return false
    }
    const operator = node.expression?.operator
    return operator === '~' || operator === '!~' || usesRegex(node.left) || usesRegex(node.right)
}

/**
 * Which contexts a filter keeps, as the server would say it. The two agree on
 * the cases of `tests-data/context-filter`.
 *
 * A regular expression goes to the server: the browser's own engine reads
 * another dialect than the server and can hang on a bad pattern, and the filter
 * of a saved connection was written by somebody else.
 */
export function evaluateContextFilter(filter: string, contexts: MatchedContext[]): FilterOutcome {
    if (filter === '') {
        return { state: 'done', matched: new Set(contexts.map((c) => c.name)) }
    }
    let root: FilterNode | null
    try {
        root = parse(filter).root as FilterNode | null
    } catch {
        return { state: 'invalid' }
    }
    if (!root) {
        return { state: 'invalid' }
    }
    if (usesRegex(root)) {
        return { state: 'server' }
    }
    try {
        const evaluator = new Evaluator()
        const kept = contexts.filter(({ name, cluster, user, namespace }) =>
            evaluator.evaluate(root, new FlyqlRecord({ name, cluster, user, namespace })),
        )
        return { state: 'done', matched: new Set(kept.map((c) => c.name)) }
    } catch {
        return { state: 'server' }
    }
}

/**
 * The filter as the form shows it: the text of the editor, and the contexts
 * picked in the table. It is stored as one filter, `(text) and name in [...]
 * and name not in [...]`.
 */
export interface ContextFilterParts {
    text: string
    included: string[]
    excluded: string[]
}

export type ContextPick = 'included' | 'excluded'

export function joinContextFilter({ text, included, excluded }: ContextFilterParts): string {
    if (included.length === 0 && excluded.length === 0) {
        return text
    }
    const list = (names: string[]) => `[${names.map(flyqlValue).join(', ')}]`
    return [
        text.trim() && `(${text})`,
        included.length > 0 && `name in ${list(included)}`,
        excluded.length > 0 && `name not in ${list(excluded)}`,
    ]
        .filter(Boolean)
        .join(' and ')
}

const quoted = String.raw`"(?:[^"\\]|\\"|\\(?!"))*"`
const names = String.raw`\[(${quoted}(?:, ${quoted})*)\]`
const stored = new RegExp(
    String.raw`^(?:\(([\s\S]+)\)(?: and |$))?(?:name in ${names})?(?: and )?(?:name not in ${names})?$`,
)

function readNames(list: string | undefined): string[] {
    return (list?.match(new RegExp(quoted, 'g')) ?? []).map((name) => name.slice(1, -1).replace(/\\"/g, '"'))
}

/** Anything `joinContextFilter` would not write in the same way stays text. */
export function splitContextFilter(filter: string): ContextFilterParts {
    const whole = { text: filter, included: [], excluded: [] }
    const found = stored.exec(filter)
    if (!found) {
        return whole
    }
    const parts = { text: found[1] ?? '', included: readNames(found[2]), excluded: readNames(found[3]) }
    if (joinContextFilter(parts) !== filter) {
        return whole
    }
    if (parts.text) {
        // `(a) or (b) and name in [...]`: the outer parentheses are not a pair.
        try {
            parse(parts.text)
        } catch {
            return whole
        }
    }
    return parts
}

/** Adds the context to one list, or takes it out when it is there. It is never in both. */
export function toggleContext(parts: ContextFilterParts, pick: ContextPick, name: string): ContextFilterParts {
    const without = {
        ...parts,
        included: parts.included.filter((n) => n !== name),
        excluded: parts.excluded.filter((n) => n !== name),
    }
    return parts[pick].includes(name) ? without : { ...without, [pick]: [...without[pick], name] }
}

/** Every word is somewhere in the row; upper and lower case are the same. */
export function matchesSearch(values: string[], search: string): boolean {
    const text = values.join('\n').toLowerCase()
    return search
        .toLowerCase()
        .split(/\s+/)
        .every((word) => text.includes(word))
}

export function searchContexts(contexts: ListedContext[], search: string): ListedContext[] {
    return contexts.filter((c) => matchesSearch([c.name, c.cluster, c.user, c.namespace], search))
}
