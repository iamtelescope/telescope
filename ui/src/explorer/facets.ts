import type { FacetColumnResult, FacetsResult, FacetValueResult } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { readStorage, writeStorage } from '@/app/storage'
import { formatKey } from 'flyql'
import { flyqlNull, flyqlValue } from '@/sdk/flyqlSerialize'

/** How many values a facet shows before the rest scroll. */
export const facetShownValues = 10

/** How many rows of values are drawn at once; more follow on scroll. */
export const facetDrawnValues = 100

/** The values the server gives a facet with no limit asked, and what each "Load more" asks for. */
const facetFirstLimit = 100
const facetLoadLimits = [1000, 10000]

/** The limit of the next "Load more", or null at the most the server gives. */
export function nextFacetLimit(limit: number): number | null {
    return facetLoadLimits.find((l) => l > limit) ?? null
}

/** The limit a search starts from. */
export const facetSearchLimit = facetFirstLimit

/** The server refuses a longer search. */
export const facetSearchMaxLength = 256

/** The width of the facets panel, in percent of the results card. */
export const facetPanelMinWidth = 10
export const facetPanelMaxWidth = 40
export const facetPanelDefaultWidth = 20

export interface FacetColumnInfo {
    name: string
    displayName: string
    type: string
    /** A Map column: each of its keys is a facet of its own. */
    byKey?: boolean
}

/** What a facet counts: a column, or one key of a Map column. */
export interface FacetRef {
    column: string
    key?: string
}

export const sameFacet = (a: FacetRef, b: FacetRef) => a.column === b.column && a.key === b.key

/** The facet as it is in a query: `level`, `LogAttributes.'http.route'`. */
export function facetPath({ column, key }: FacetRef): string {
    return formatKey(key === undefined ? [column] : [column, key])
}

const mapType = /^\s*map\s*[(<]/i

/** The type of the values in a Map: `Map(LowCardinality(String), UInt64)` holds `UInt64`. */
export function mapValueType(type: string): string {
    const open = type.search(/[(<]/)
    let depth = 0
    for (let i = open + 1; i < type.length; i++) {
        if ('(<'.includes(type[i])) {
            depth++
        } else if (')>'.includes(type[i])) {
            depth--
        } else if (type[i] === ',' && depth === 0) {
            return type.slice(i + 1, -1).trim()
        }
    }
    return ''
}

/**
 * The facet columns of a source: the severity column first, the Map columns
 * with their many keys last, the rest in the order of its columns.
 */
export function sourceFacetColumns(source: Source): FacetColumnInfo[] {
    const columns = Object.entries(source.columns ?? {})
        .filter(([name, column]) => column.facet && name !== source.time_column)
        .map(([name, column]) => ({
            name,
            displayName: column.display_name || name,
            type: column.type ?? '',
            ...(mapType.test(column.type ?? '') ? { byKey: true } : {}),
        }))
    const severity = columns.filter((c) => c.name === source.severity_column)
    const rest = columns.filter((c) => c.name !== source.severity_column)
    return [...severity, ...rest.filter((c) => !c.byKey), ...rest.filter((c) => c.byKey)]
}

const maxUint64 = 2n ** 64n - 1n
const minInt64 = -(2n ** 63n)

const numericType =
    /^(nullable\(|lowcardinality\()*(u?int\d*|float\d*|double|decimal|tinyint|smallint|bigint|largeint|number)/i

export function isNumericType(type: string): boolean {
    return numericType.test(type.trim())
}

/**
 * The value an `=` / `!=` button puts in the query: a number for a numeric
 * column, the FlyQL null for a value that is not there, text otherwise. An
 * integer past 2^53 goes as a bigint, or the query would hold a rounded one;
 * past 64 bits FlyQL itself would round it, so it stays text.
 */
export function facetFilterValue(value: string | null, type: string): unknown {
    if (value === null) {
        return flyqlNull
    }
    if (isNumericType(type) && value.trim() !== '' && Number.isFinite(Number(value))) {
        if (/^-?\d+$/.test(value) && !Number.isSafeInteger(Number(value))) {
            const exact = BigInt(value)
            return exact >= minInt64 && exact <= maxUint64 ? exact : value
        }
        return Number(value)
    }
    return value
}

/** The loaded values that match a search. */
export function matchingFacetValues<T extends FacetValueResult>(values: T[], search: string): T[] {
    const needle = search.trim().toLowerCase()
    return needle ? values.filter((v) => (v.value ?? '').toLowerCase().includes(needle)) : values
}

/** The rows of a value under the selected values, or all its rows when nothing is selected. */
export function facetEffectiveCount(value: FacetValueResult): number {
    return value.narrowed ?? value.count
}

/** A facet as it is with nothing selected. */
export function plainFacet({ narrowed_other: _other, ...facet }: FacetColumnResult): FacetColumnResult {
    return { ...facet, values: facet.values.map(({ value, count }) => ({ value, count })) }
}

/** The facets as they are with nothing selected. */
export function withoutNarrowedCounts(facets: FacetsResult): FacetsResult {
    return { ...facets, columns: facets.columns.map(plainFacet) }
}

/** The narrowed counts of `fresh` on the values of `facet`. */
export function narrowFacet(facet: FacetColumnResult, fresh: FacetColumnResult): FacetColumnResult {
    const atMost = (narrowed: number | undefined, count: number) =>
        narrowed === undefined ? {} : { narrowed: Math.min(narrowed, count) }
    const plain = plainFacet(facet)
    const byValue = new Map(fresh.values.map((v) => [v.value, v.narrowed]))
    const other = atMost(fresh.narrowed_other, plain.other).narrowed
    return {
        ...plain,
        values: plain.values.map((v) => ({ ...v, ...atMost(byValue.get(v.value), v.count) })),
        ...(other === undefined ? {} : { narrowed_other: other }),
    }
}

/**
 * The counts of a new selection on the facets on screen. Only the narrowed ones
 * are taken: the values, their order and their own counts are of the last run,
 * and rows that came in since then must not move them.
 */
export function withNarrowedCounts(facets: FacetsResult, recount: FacetsResult): FacetsResult {
    return {
        ...facets,
        columns: facets.columns.map((column) => {
            const fresh = recount.columns.find((c) => c.name === column.name && c.key === column.key)
            return fresh ? narrowFacet(column, fresh) : plainFacet(column)
        }),
    }
}

/** How many keys of a Map column the panel shows before "Show all". */
export const facetShownKeys = 10

/**
 * The facets of a Map column that match the search: the loaded ones, and each
 * key with a selected value that is not among them, so a choice never drops out
 * of the panel. A search that matches the column itself keeps all its keys.
 */
export function facetKeys(
    column: FacetColumnInfo,
    facets: FacetColumnResult[],
    selected: SelectedFacet[],
    search: string,
): { key: string; facet?: FacetColumnResult }[] {
    const loaded = facets.flatMap((f) =>
        f.name === column.name && f.key !== undefined ? [{ key: f.key, facet: f }] : [],
    )
    const missing = [
        ...new Set(selected.flatMap((s) => (s.column === column.name && s.key !== undefined ? [s.key] : []))),
    ].filter((key) => !loaded.some((f) => f.key === key))
    const all: { key: string; facet?: FacetColumnResult }[] = [...loaded, ...missing.map((key) => ({ key }))]
    const needle = search.trim().toLowerCase()
    return matchesColumnSearch(column, search) ? all : all.filter((f) => f.key.toLowerCase().includes(needle))
}

/** The first keys, and every later one with a selected value. */
export function visibleFacetKeys<T extends { key: string }>(
    column: string,
    keys: T[],
    selected: SelectedFacet[],
    expanded: boolean,
): T[] {
    return expanded
        ? keys
        : keys.filter((k, i) => i < facetShownKeys || selected.some((s) => sameFacet(s, { column, key: k.key })))
}

export function matchesColumnSearch(column: FacetColumnInfo, search: string): boolean {
    const needle = search.trim().toLowerCase()
    return !needle || column.name.toLowerCase().includes(needle) || column.displayName.toLowerCase().includes(needle)
}

export interface FacetPanelPrefs {
    open: boolean
    width: number
}

const prefsKey = (slug: string) => `telescope-facets:${slug}`

export function clampFacetPanelWidth(width: number): number {
    if (!Number.isFinite(width)) {
        return facetPanelDefaultWidth
    }
    return Math.round(Math.min(facetPanelMaxWidth, Math.max(facetPanelMinWidth, width)) * 10) / 10
}

export function parseFacetPanelPrefs(raw: string | null): FacetPanelPrefs {
    const fallback = { open: true, width: facetPanelDefaultWidth }
    if (!raw) {
        return fallback
    }
    try {
        const parsed: unknown = JSON.parse(raw)
        if (typeof parsed !== 'object' || parsed === null) {
            return fallback
        }
        const { open, width } = parsed as Record<string, unknown>
        return {
            open: typeof open === 'boolean' ? open : fallback.open,
            width: typeof width === 'number' ? clampFacetPanelWidth(width) : fallback.width,
        }
    } catch {
        return fallback
    }
}

export function readFacetPanelPrefs(slug: string): FacetPanelPrefs {
    return parseFacetPanelPrefs(readStorage(prefsKey(slug)))
}

export function writeFacetPanelPrefs(slug: string, prefs: FacetPanelPrefs): void {
    writeStorage(prefsKey(slug), JSON.stringify(prefs))
}

/** A value chosen in the facets panel: kept apart from the query, joined to it only on the wire. */
export interface SelectedFacet extends FacetRef {
    operator: '=' | '!='
    value: string | null
}

export type FacetValueState = 'included' | 'excluded' | null

const sameValue = (a: SelectedFacet, facet: FacetRef, value: string | null) => sameFacet(a, facet) && a.value === value

export function facetValueState(selected: SelectedFacet[], facet: FacetRef, value: string | null): FacetValueState {
    const found = selected.find((s) => sameValue(s, facet, value))
    if (!found) {
        return null
    }
    return found.operator === '=' ? 'included' : 'excluded'
}

/** The checkbox: an unselected value is included; an included or excluded one is let go. */
export function toggleFacetValue(selected: SelectedFacet[], facet: FacetRef, value: string | null): SelectedFacet[] {
    if (selected.some((s) => sameValue(s, facet, value))) {
        return removeFacetValue(selected, facet, value)
    }
    return [...selected, { ...facet, operator: '=', value }]
}

export function excludeFacetValue(selected: SelectedFacet[], facet: FacetRef, value: string | null): SelectedFacet[] {
    return [...removeFacetValue(selected, facet, value), { ...facet, operator: '!=', value }]
}

/** Only this value of the column: every other choice on the column is dropped. */
export function onlyFacetValue(selected: SelectedFacet[], facet: FacetRef, value: string | null): SelectedFacet[] {
    return [...selected.filter((s) => !sameFacet(s, facet)), { ...facet, operator: '=', value }]
}

export function removeFacetValue(selected: SelectedFacet[], facet: FacetRef, value: string | null): SelectedFacet[] {
    return selected.filter((s) => !sameValue(s, facet, value))
}

/** A value in the panel; `unknown` when it is selected, but its rows were not counted. */
export interface ShownFacetValue extends FacetValueResult {
    unknown?: boolean
}

/**
 * The selected values of a column that the loaded values do not hold, so a
 * choice never drops out of the list. With every value loaded such a one has no
 * rows; otherwise its count is not known.
 */
export function selectedValuesMissing(
    selected: SelectedFacet[],
    facet: FacetRef,
    values: FacetValueResult[],
    truncated: boolean,
): ShownFacetValue[] {
    return selected
        .filter((s) => sameFacet(s, facet) && !values.some((v) => v.value === s.value))
        .map((s) => ({ value: s.value, count: 0, ...(truncated ? { unknown: true } : {}) }))
}

/**
 * In ClickHouse a key that a row does not have reads as an empty text, so the
 * empty value of a key asks for the key as well.
 */
function condition(facet: FacetRef, operator: string, value: string | null, type: string): string {
    const path = facetPath(facet)
    const valueType = facet.key === undefined ? type : mapValueType(type)
    const plain = `${path} ${operator} ${flyqlValue(facetFilterValue(value, valueType))}`
    return facet.key !== undefined && value === '' && operator === '=' ? `(${plain} and ${path} != null)` : plain
}

/**
 * FlyQL for the selected values: the included values of a column joined with
 * `or`, its excluded ones with `and`, and the columns with `and`.
 */
export function selectedFacetsQuery(selected: SelectedFacet[], types: Record<string, string>): string {
    const facets = selected.filter((s, i) => selected.findIndex((other) => sameFacet(s, other)) === i)
    const parts: string[] = []
    for (const facet of facets) {
        const type = types[facet.column] ?? ''
        const included = selected.filter((s) => sameFacet(s, facet) && s.operator === '=')
        const excluded = selected.filter((s) => sameFacet(s, facet) && s.operator === '!=')
        if (included.length === 1) {
            parts.push(condition(facet, '=', included[0].value, type))
        } else if (included.length > 1) {
            parts.push(`(${included.map((s) => condition(facet, '=', s.value, type)).join(' or ')})`)
        }
        for (const s of excluded) {
            parts.push(condition(facet, '!=', s.value, type))
        }
    }
    return parts.join(' and ')
}

/** The query that reads the rows: the main query, in parentheses, and the selected values. */
export function withSelectedFacets(query: string, selected: SelectedFacet[], types: Record<string, string>): string {
    const facets = selectedFacetsQuery(selected, types)
    if (!facets) {
        return query
    }
    return query.trim() ? `(${query}) and ${facets}` : facets
}

/** The selected values as they go in the URL: `[[column, operator, value], ...]`, with the key of a Map column last. */
export function writeSelectedFacets(selected: SelectedFacet[]): string {
    return JSON.stringify(selected.map((s) => [s.column, s.operator, s.value, ...(s.key === undefined ? [] : [s.key])]))
}

/** The `facets` URL parameter, strictly: anything that is not a list of known columns is left out. */
export function readSelectedFacets(raw: string | null, columns: Set<string>): SelectedFacet[] {
    if (!raw) {
        return []
    }
    let parsed: unknown
    try {
        parsed = JSON.parse(raw)
    } catch {
        return []
    }
    if (!Array.isArray(parsed)) {
        return []
    }
    const out: SelectedFacet[] = []
    for (const item of parsed) {
        if (!Array.isArray(item) || (item.length !== 3 && item.length !== 4)) {
            continue
        }
        const [column, operator, value, key] = item as unknown[]
        if (typeof column !== 'string' || !columns.has(column)) {
            continue
        }
        if (operator !== '=' && operator !== '!=') {
            continue
        }
        if (value !== null && typeof value !== 'string') {
            continue
        }
        if (item.length === 4 && typeof key !== 'string') {
            continue
        }
        const facet = typeof key === 'string' ? { column, key } : { column }
        if (out.some((s) => sameValue(s, facet, value))) {
            continue
        }
        out.push({ ...facet, operator, value })
    }
    return out
}

/** A selected value as the FlyQL condition it adds: `level = "info"`, `status != 500`, `pod = null`. */
export function selectedFacetCondition(s: SelectedFacet, type: string): string {
    return condition(s, s.operator, s.value, type)
}
