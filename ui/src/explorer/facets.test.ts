import { describe, expect, it } from 'vitest'
import { formatKey } from 'flyql'

import type { Source } from '@/api/sources'
import { flyqlNull, flyqlValue } from '@/sdk/flyqlSerialize'
import * as sel from './facets'
import {
    clampFacetPanelWidth,
    facetFilterValue,
    facetOtherRows,
    facetPanelDefaultWidth,
    facetPanelMaxWidth,
    isNumericType,
    matchesColumnSearch,
    parseFacetPanelPrefs,
    sourceFacetColumns,
    visibleFacetValues,
} from './facets'

const values = (n: number) => Array.from({ length: n }, (_, i) => ({ value: `v${i}`, count: 100 - i }))

describe('sourceFacetColumns', () => {
    it('keeps the flagged columns in source order, never the time column', () => {
        const source = {
            time_column: 'ts',
            columns: {
                ts: { display_name: '', type: 'DateTime', facet: true },
                level: { display_name: 'Level', type: 'String', facet: true },
                body: { display_name: '', type: 'String', facet: false },
                status: { display_name: '', type: 'UInt16', facet: true },
            },
        } as unknown as Source
        expect(sourceFacetColumns(source)).toEqual([
            { name: 'level', displayName: 'Level', type: 'String' },
            { name: 'status', displayName: 'status', type: 'UInt16' },
        ])
    })

    it('puts the severity column first', () => {
        const source = {
            time_column: 'ts',
            severity_column: 'level',
            columns: {
                service: { display_name: '', type: 'String', facet: true },
                level: { display_name: '', type: 'String', facet: true },
                host: { display_name: '', type: 'String', facet: true },
            },
        } as unknown as Source
        expect(sourceFacetColumns(source).map((c) => c.name)).toEqual(['level', 'service', 'host'])
    })
})

describe('facetFilterValue', () => {
    it('gives a number for a numeric column, text otherwise, and null for no value', () => {
        expect(facetFilterValue('200', 'UInt16')).toBe(200)
        expect(facetFilterValue('200', 'Nullable(Int32)')).toBe(200)
        expect(facetFilterValue('1.5', 'LowCardinality(Float64)')).toBe(1.5)
        expect(facetFilterValue('200', 'String')).toBe('200')
        expect(facetFilterValue('', 'UInt16')).toBe('')
        expect(facetFilterValue(null, 'String')).toBe(flyqlNull)
        expect(flyqlValue(facetFilterValue(null, 'String'))).toBe('null')
        expect(flyqlValue(facetFilterValue('err"or', 'String'))).toBe('"err\\"or"')
    })

    it('keeps every digit of a large integer', () => {
        const written = (value: string, type: string) => flyqlValue(facetFilterValue(value, type))
        expect(written('12345678901234567891', 'UInt64')).toBe('12345678901234567891')
        expect(written('-9007199254740993', 'Int64')).toBe('-9007199254740993')
        expect(written('340282366920938463463374607431768211455', 'UInt128')).toBe(
            '"340282366920938463463374607431768211455"',
        )
    })

    it('knows the numeric types', () => {
        expect(isNumericType('BIGINT')).toBe(true)
        expect(isNumericType('number')).toBe(true)
        expect(isNumericType('DateTime64(9)')).toBe(false)
        expect(isNumericType('String')).toBe(false)
    })
})

describe('visibleFacetValues', () => {
    it('shows ten and hides the rest until expanded', () => {
        expect(visibleFacetValues(values(25), '', false)).toMatchObject({ hidden: 15 })
        expect(visibleFacetValues(values(25), '', false).shown).toHaveLength(10)
        expect(visibleFacetValues(values(25), '', true)).toMatchObject({ hidden: 0 })
        expect(visibleFacetValues(values(25), '', true).shown).toHaveLength(25)
        expect(visibleFacetValues(values(4), '', false)).toMatchObject({ hidden: 0 })
    })

    it('searches the loaded values, case ignored', () => {
        const got = visibleFacetValues(
            [
                { value: 'Error', count: 2 },
                { value: 'info', count: 1 },
                { value: null, count: 1 },
            ],
            'ERR',
            false,
        )
        expect(got.shown).toEqual([{ value: 'Error', count: 2 }])
    })
})

describe('facetOtherRows', () => {
    it('adds the rows of the values not on screen to the server other', () => {
        const all = values(12)
        expect(facetOtherRows({ name: 'x', values: all, other: 5, truncated: true }, all.slice(10))).toBe(5 + 90 + 89)
    })
})

describe('matchesColumnSearch', () => {
    it('matches the name or the display name', () => {
        const column = { name: 'SeverityText', displayName: 'Level', type: 'String' }
        expect(matchesColumnSearch(column, '')).toBe(true)
        expect(matchesColumnSearch(column, 'sever')).toBe(true)
        expect(matchesColumnSearch(column, 'lev')).toBe(true)
        expect(matchesColumnSearch(column, 'host')).toBe(false)
    })
})

describe('parseFacetPanelPrefs', () => {
    it('falls back to an open panel of the default width on garbage', () => {
        const fallback = { open: true, width: facetPanelDefaultWidth }
        expect(parseFacetPanelPrefs(null)).toEqual(fallback)
        expect(parseFacetPanelPrefs('not json')).toEqual(fallback)
        expect(parseFacetPanelPrefs('[1]')).toEqual(fallback)
        expect(parseFacetPanelPrefs('{"open":"yes","width":"wide"}')).toEqual(fallback)
    })

    it('keeps a stored choice and clamps the width', () => {
        expect(parseFacetPanelPrefs('{"open":false,"width":30}')).toEqual({ open: false, width: 30 })
        expect(parseFacetPanelPrefs('{"open":true,"width":99999}')).toEqual({ open: true, width: facetPanelMaxWidth })
        expect(clampFacetPanelWidth(Number.NaN)).toBe(facetPanelDefaultWidth)
    })
})

describe('selected facets', () => {
    const q = (v: string) => flyqlValue(v)
    const types = { level: 'String', status: 'UInt16', 'k8s.pod': 'String' }

    it('includes on the first click and lets go on the second', () => {
        const once = sel.toggleFacetValue([], 'level', 'info')
        expect(once).toEqual([{ column: 'level', operator: '=', value: 'info' }])
        expect(sel.facetValueState(once, 'level', 'info')).toBe('included')
        expect(sel.toggleFacetValue(once, 'level', 'info')).toEqual([])
    })

    it('lets go of an excluded value on a click', () => {
        const excluded = sel.excludeFacetValue([], 'level', 'debug')
        expect(sel.facetValueState(excluded, 'level', 'debug')).toBe('excluded')
        expect(sel.toggleFacetValue(excluded, 'level', 'debug')).toEqual([])
    })

    it('turns an included value into an excluded one', () => {
        const next = sel.excludeFacetValue(sel.toggleFacetValue([], 'level', 'info'), 'level', 'info')
        expect(next).toEqual([{ column: 'level', operator: '!=', value: 'info' }])
    })

    it('keeps only one value of the column and the other columns as they are', () => {
        let s = sel.toggleFacetValue([], 'level', 'info')
        s = sel.excludeFacetValue(s, 'level', 'debug')
        s = sel.toggleFacetValue(s, 'status', '500')
        expect(sel.onlyFacetValue(s, 'level', 'warn')).toEqual([
            { column: 'status', operator: '=', value: '500' },
            { column: 'level', operator: '=', value: 'warn' },
        ])
    })

    it('joins included values with or, excluded ones and columns with and', () => {
        let s = sel.toggleFacetValue([], 'level', 'info')
        s = sel.toggleFacetValue(s, 'level', 'warn')
        s = sel.excludeFacetValue(s, 'status', '500')
        s = sel.toggleFacetValue(s, 'k8s.pod', null)
        expect(sel.selectedFacetsQuery(s, types)).toBe(
            `(level = ${q('info')} or level = ${q('warn')}) and status != 500 and ${formatKey(['k8s.pod'])} = null`,
        )
    })

    it('puts the main query in parentheses before the selected values', () => {
        const s = sel.toggleFacetValue([], 'level', 'info')
        expect(sel.withSelectedFacets('a = 1 or b = 2', s, types)).toBe(`(a = 1 or b = 2) and level = ${q('info')}`)
        expect(sel.withSelectedFacets('', s, types)).toBe(`level = ${q('info')}`)
        expect(sel.withSelectedFacets('a = 1', [], types)).toBe('a = 1')
    })

    it('reads back what it writes', () => {
        let s = sel.toggleFacetValue([], 'level', 'info')
        s = sel.excludeFacetValue(s, 'k8s.pod', null)
        expect(sel.readSelectedFacets(sel.writeSelectedFacets(s), new Set(['level', 'k8s.pod']))).toEqual(s)
    })

    it('leaves out what is not a known column or not a well-formed entry', () => {
        const raw = JSON.stringify([
            ['level', '=', 'info'],
            ['gone', '=', 'x'],
            ['level', '>', 'x'],
            ['level', '=', 5],
            ['level', '!=', 'info'],
            'junk',
        ])
        expect(sel.readSelectedFacets(raw, new Set(['level']))).toEqual([
            { column: 'level', operator: '=', value: 'info' },
        ])
        expect(sel.readSelectedFacets('not json', new Set(['level']))).toEqual([])
        expect(sel.readSelectedFacets('{}', new Set(['level']))).toEqual([])
    })

    it('keeps a selected value in the list when the loaded values lack it', () => {
        const s = sel.toggleFacetValue([], 'level', 'fatal')
        expect(sel.selectedValuesMissing(s, 'level', [{ value: 'info', count: 3 }])).toEqual([
            { value: 'fatal', count: 0 },
        ])
        expect(sel.selectedValuesMissing(s, 'level', [{ value: 'fatal', count: 1 }])).toEqual([])
    })

    it('shows a selected value as the FlyQL condition it adds', () => {
        expect(sel.selectedFacetCondition({ column: 'level', operator: '=', value: 'info' }, 'String')).toBe(
            `level = ${q('info')}`,
        )
        expect(sel.selectedFacetCondition({ column: 'status', operator: '!=', value: '500' }, 'UInt16')).toBe(
            'status != 500',
        )
        expect(sel.selectedFacetCondition({ column: 'level', operator: '=', value: null }, 'String')).toBe(
            'level = null',
        )
    })
})
