import type { FacetColumnResult, FacetValueResult } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { readStorage, writeStorage } from '@/app/storage'
import { formatKey } from 'flyql'
import { flyqlNull, flyqlValue } from '@/sdk/flyqlSerialize'

/** How many values a facet shows before "Show more". */
export const facetShownValues = 10

/** The width of the facets panel, in percent of the results card. */
export const facetPanelMinWidth = 10
export const facetPanelMaxWidth = 40
export const facetPanelDefaultWidth = 20

export interface FacetColumnInfo {
    name: string
    displayName: string
    type: string
}

/** The facet columns of a source: the severity column first, the rest in the order of its columns. */
export function sourceFacetColumns(source: Source): FacetColumnInfo[] {
    const columns = Object.entries(source.columns ?? {})
        .filter(([name, column]) => column.facet && name !== source.time_column)
        .map(([name, column]) => ({ name, displayName: column.display_name || name, type: column.type ?? '' }))
    const severity = columns.filter((c) => c.name === source.severity_column)
    return [...severity, ...columns.filter((c) => c.name !== source.severity_column)]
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

/** The values to draw: all that match the search, cut to ten unless expanded. */
export function visibleFacetValues(
    values: FacetValueResult[],
    search: string,
    expanded: boolean,
): { shown: FacetValueResult[]; hidden: number } {
    const needle = search.trim().toLowerCase()
    const matching = needle ? values.filter((v) => (v.value ?? '').toLowerCase().includes(needle)) : values
    if (expanded || matching.length <= facetShownValues) {
        return { shown: matching, hidden: 0 }
    }
    return { shown: matching.slice(0, facetShownValues), hidden: matching.length - facetShownValues }
}

/** Rows not in the values that are on screen: the server's `other` and the values "Show more" hides. */
export function facetOtherRows(facet: FacetColumnResult, hidden: FacetValueResult[]): number {
    return facet.other + hidden.reduce((sum, v) => sum + v.count, 0)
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
export interface SelectedFacet {
    column: string
    operator: '=' | '!='
    value: string | null
}

export type FacetValueState = 'included' | 'excluded' | null

const sameValue = (a: SelectedFacet, column: string, value: string | null) => a.column === column && a.value === value

export function facetValueState(selected: SelectedFacet[], column: string, value: string | null): FacetValueState {
    const found = selected.find((s) => sameValue(s, column, value))
    if (!found) {
        return null
    }
    return found.operator === '=' ? 'included' : 'excluded'
}

/** The checkbox: an unselected value is included; an included or excluded one is let go. */
export function toggleFacetValue(selected: SelectedFacet[], column: string, value: string | null): SelectedFacet[] {
    if (selected.some((s) => sameValue(s, column, value))) {
        return removeFacetValue(selected, column, value)
    }
    return [...selected, { column, operator: '=', value }]
}

export function excludeFacetValue(selected: SelectedFacet[], column: string, value: string | null): SelectedFacet[] {
    return [...removeFacetValue(selected, column, value), { column, operator: '!=', value }]
}

/** Only this value of the column: every other choice on the column is dropped. */
export function onlyFacetValue(selected: SelectedFacet[], column: string, value: string | null): SelectedFacet[] {
    return [...selected.filter((s) => s.column !== column), { column, operator: '=', value }]
}

export function removeFacetValue(selected: SelectedFacet[], column: string, value: string | null): SelectedFacet[] {
    return selected.filter((s) => !sameValue(s, column, value))
}

/** The selected values of a column that the loaded values do not hold, so a choice never drops out of the list. */
export function selectedValuesMissing(
    selected: SelectedFacet[],
    column: string,
    values: FacetValueResult[],
): FacetValueResult[] {
    return selected
        .filter((s) => s.column === column && !values.some((v) => v.value === s.value))
        .map((s) => ({ value: s.value, count: 0 }))
}

function condition(key: string, operator: string, value: string | null, type: string): string {
    return `${key} ${operator} ${flyqlValue(facetFilterValue(value, type))}`
}

/**
 * FlyQL for the selected values: the included values of a column joined with
 * `or`, its excluded ones with `and`, and the columns with `and`.
 */
export function selectedFacetsQuery(selected: SelectedFacet[], types: Record<string, string>): string {
    const columns = [...new Set(selected.map((s) => s.column))]
    const parts: string[] = []
    for (const column of columns) {
        const key = formatKey([column])
        const type = types[column] ?? ''
        const included = selected.filter((s) => s.column === column && s.operator === '=')
        const excluded = selected.filter((s) => s.column === column && s.operator === '!=')
        if (included.length === 1) {
            parts.push(condition(key, '=', included[0].value, type))
        } else if (included.length > 1) {
            parts.push(`(${included.map((s) => condition(key, '=', s.value, type)).join(' or ')})`)
        }
        for (const s of excluded) {
            parts.push(condition(key, '!=', s.value, type))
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

/** The selected values as they go in the URL: `[[column, operator, value], ...]`. */
export function writeSelectedFacets(selected: SelectedFacet[]): string {
    return JSON.stringify(selected.map((s) => [s.column, s.operator, s.value]))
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
        if (!Array.isArray(item) || item.length !== 3) {
            continue
        }
        const [column, operator, value] = item as unknown[]
        if (typeof column !== 'string' || !columns.has(column)) {
            continue
        }
        if (operator !== '=' && operator !== '!=') {
            continue
        }
        if (value !== null && typeof value !== 'string') {
            continue
        }
        if (out.some((s) => sameValue(s, column, value))) {
            continue
        }
        out.push({ column, operator, value })
    }
    return out
}

/** A selected value as the FlyQL condition it adds: `level = "info"`, `status != 500`, `pod = null`. */
export function selectedFacetCondition(s: SelectedFacet, type: string): string {
    return condition(formatKey([s.column]), s.operator, s.value, type)
}
