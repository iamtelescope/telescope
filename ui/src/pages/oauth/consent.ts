import type { ConsentSet, GrantInput, GrantSet, McpConnection } from '@/api/oauth'

const HOUR = 3600
const DAY = 24 * HOUR

/** The "access until" choices, in seconds from now. */
const DURATIONS = [HOUR, 8 * HOUR, DAY, 7 * DAY, 30 * DAY]

/** The choice that sends no end of access. */
export const NO_END = 'never'

/** The start of a choice that is a moment and not a length: the end a connection already has. */
const AT = 'at:'

/** The choice that keeps the end of access a connection already has. */
export function keepChoice(expiresAt: string, format: (iso: string) => string): UntilChoice {
    return { value: AT + expiresAt, content: `Keep: ${format(expiresAt)}` }
}

export interface UntilChoice {
    value: string
    content: string
}

/** A length of time in words: "1 hour", "8 hours", "7 days". Whole days from two days up, hours below. */
export function durationLabel(seconds: number): string {
    if (seconds >= 2 * DAY && seconds % DAY === 0) {
        return `${seconds / DAY} days`
    }
    const hours = Math.round(seconds / HOUR)
    return hours === 1 ? '1 hour' : `${hours} hours`
}

/**
 * What the "access until" picker offers for a set. A set that needs an end has
 * no "no end" choice and stops at the server's ceiling -- and offers the
 * ceiling itself, when it is not one of the usual lengths, so the longest
 * allowed time can always be picked.
 */
export function untilChoices(set: Pick<ConsentSet, 'needs_until'>, maxSeconds: number): UntilChoice[] {
    if (!set.needs_until) {
        return [
            { value: NO_END, content: 'No end' },
            ...DURATIONS.map((s) => ({ value: String(s), content: durationLabel(s) })),
        ]
    }
    const allowed = DURATIONS.filter((s) => s <= maxSeconds)
    if (maxSeconds > 0 && !allowed.includes(maxSeconds)) {
        allowed.push(maxSeconds)
    }
    return allowed.map((s) => ({ value: String(s), content: durationLabel(s) }))
}

/** The choice a set starts on: no end where that is allowed, else the server's default, held under the ceiling. */
export function defaultUntil(set: Pick<ConsentSet, 'needs_until'>, defaultSeconds: number, maxSeconds: number): string {
    if (!set.needs_until) {
        return NO_END
    }
    const choices = untilChoices(set, maxSeconds).map((c) => Number(c.value))
    const wanted = Math.min(defaultSeconds, maxSeconds)
    // The longest offered length that does not pass the default.
    const fitting = choices.filter((s) => s <= wanted)
    return String(fitting.length > 0 ? Math.max(...fitting) : (choices[0] ?? wanted))
}

/**
 * The RFC 3339 end of access for a choice, or undefined for no end. A minute
 * is taken off: the server refuses an end past its ceiling, and the request
 * reaches it a moment after this was computed.
 */
export function untilFor(choice: string, now = Date.now()): string | undefined {
    if (choice.startsWith(AT)) {
        return choice.slice(AT.length)
    }
    const seconds = Number(choice)
    if (!Number.isFinite(seconds) || seconds <= 0) {
        return undefined
    }
    return new Date(now + (seconds - 60) * 1000).toISOString()
}

/**
 * True when the page is drawn inside another page. The consent screen refuses
 * to work there: a page around it could cover who asks and put its own words
 * over the Allow button. The server forbids framing of the consent address,
 * but a frame that already holds the application can get here with no new
 * document, and so with no new policy. A window that cannot be compared (the
 * browser throws on a cross-origin read) counts as framed.
 */
export function isFramed(win: { self: unknown; top: unknown }): boolean {
    try {
        return win.self !== win.top
    } catch {
        return true
    }
}

export interface GrantDraft {
    name: string
    /** Empty until the reader picks one, where nothing is chosen in advance. */
    set: GrantSet | ''
    rawQuery: boolean
    /** True when the set is narrowed to `sources`. */
    chosen: boolean
    sources: string[]
    until: string
}

/**
 * The request body for a draft. What the chosen set cannot carry is left out
 * rather than sent and refused: raw SQL and a list of sources belong to one
 * set each, and switching sets must not smuggle the other's choices along.
 */
export function grantFor(draft: GrantDraft, set: ConsentSet, now = Date.now()): GrantInput {
    const rawQuery = draft.rawQuery && set.permissions.some((p) => p.optional && p.name === 'raw_query')
    return {
        name: draft.name.trim() || undefined,
        set: set.name,
        raw_query: rawQuery,
        sources: set.picks_sources && draft.chosen ? draft.sources : [],
        until: untilFor(draft.until, now),
    }
}

/**
 * The form of a connection as it is now: its name, its set, the sources it is
 * narrowed to, and its own end of access as the "keep" choice.
 */
export function draftFromConnection(connection: McpConnection): GrantDraft {
    const sources = connection.scopes.filter((s) => s.kind === 'source')
    const named = sources.flatMap((s) => (s.object ? [s.object.slug] : []))
    return {
        name: connection.name,
        set: connection.set,
        rawQuery: sources.some((s) => s.permissions.includes('raw_query')),
        chosen: named.length > 0,
        sources: named,
        until: connection.expires_at ? AT + connection.expires_at : NO_END,
    }
}

/** Why the draft cannot be sent yet, or '' when it can. */
export function draftProblem(draft: GrantDraft, set: ConsentSet): string {
    if (draft.set === '') {
        return 'Choose what it may do.'
    }
    if (set.picks_sources && draft.chosen && draft.sources.length === 0) {
        return 'Choose at least one source, or allow all of them.'
    }
    if (set.needs_until && untilFor(draft.until) === undefined) {
        return 'Choose when the access ends.'
    }
    return ''
}

const SET_TITLES: Record<GrantSet, string> = {
    explore: 'Explore',
    manage: 'Manage',
    full: 'Everything you can do',
}

const SET_SUMMARIES: Record<GrantSet, string> = {
    explore: 'Read sources and search their logs. Nothing can be changed.',
    manage: 'Everything in Explore, and change sources and connections: create, edit, delete, set guardrails.',
    full: 'All your permissions, as in this browser, and they follow yours when they change.',
}

export function setTitle(set: GrantSet): string {
    return SET_TITLES[set] ?? set
}

export function setSummary(set: GrantSet): string {
    return SET_SUMMARIES[set] ?? ''
}

const KIND_TITLES: Record<string, string> = {
    source: 'On sources',
    connection: 'On connections',
    global: 'In general',
}

/** A set's permissions grouped by what they apply to, in the order the server sent them. */
export function groupPermissions<P extends { kind: string }>(permissions: P[]): { title: string; items: P[] }[] {
    const groups: { title: string; items: P[] }[] = []
    for (const p of permissions) {
        const title = KIND_TITLES[p.kind] ?? p.kind
        const group = groups.find((g) => g.title === title)
        if (group) {
            group.items.push(p)
        } else {
            groups.push({ title, items: [p] })
        }
    }
    return groups
}

/**
 * The host a client's metadata document lives at, when its id is an https
 * address -- the one thing about such a client that it cannot make up. Empty
 * for any other id.
 */
export function clientHost(clientId: string): string {
    if (!clientId.startsWith('https://')) {
        return ''
    }
    try {
        return new URL(clientId).host
    } catch {
        return ''
    }
}

/** What a connection reaches, for a table cell: "All sources", "2 sources", "All sources and connections". */
export function describeReach(connection: {
    set: GrantSet
    scopes: { kind: string; object: { name: string } | null }[]
}): string {
    if (connection.set === 'full') {
        return 'Everything you can do'
    }
    if (connection.set === 'manage') {
        return 'All sources and connections'
    }
    const sources = connection.scopes.filter((s) => s.kind === 'source')
    const named = sources.filter((s) => s.object !== null)
    if (sources.length === 0) {
        return 'Nothing'
    }
    if (named.length < sources.length) {
        return 'All sources'
    }
    return named.length === 1 ? named[0].object!.name : `${named.length} sources`
}
