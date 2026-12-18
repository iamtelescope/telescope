import { describe, expect, it } from 'vitest'
import { formatKey } from 'flyql'

import type { Source } from '@/api/sources'
import { flyqlNull, flyqlValue } from '@/sdk/flyqlSerialize'
import * as sel from './facets'
import {
    clampFacetPanelWidth,
    facetEffectiveCount,
    facetFilterValue,
    facetSearchLimit,
    facetPanelDefaultWidth,
    facetPanelMaxWidth,
    isNumericType,
    matchesColumnSearch,
    parseFacetPanelPrefs,
    sourceFacetColumns,
    matchingFacetValues,
    nextFacetLimit,
} from './facets'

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

describe('matchingFacetValues', () => {
    it('searches the loaded values, case ignored', () => {
        const loaded = [
            { value: 'Error', count: 2 },
            { value: 'info', count: 1 },
            { value: null, count: 1 },
        ]
        expect(matchingFacetValues(loaded, ' ERR ')).toEqual([{ value: 'Error', count: 2 }])
        expect(matchingFacetValues(loaded, ' ')).toEqual(loaded)
    })
})

describe('nextFacetLimit', () => {
    it('goes to a thousand, then to the most the server gives', () => {
        expect(nextFacetLimit(0)).toBe(1000)
        expect(nextFacetLimit(facetSearchLimit)).toBe(1000)
        expect(nextFacetLimit(1000)).toBe(10000)
        expect(nextFacetLimit(10000)).toBeNull()
    })
})

describe('facetEffectiveCount', () => {
    it('follows the selection when the server counted it, zero included', () => {
        expect(facetEffectiveCount({ value: 'a', count: 25 })).toBe(25)
        expect(facetEffectiveCount({ value: 'a', count: 25, narrowed: 0 })).toBe(0)
        expect(facetEffectiveCount({ value: 'b', count: 30, narrowed: 15 })).toBe(15)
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
        const fallback = { open: true, width: facetPanelDefaultWidth, search: 'contains' }
        expect(parseFacetPanelPrefs(null)).toEqual(fallback)
        expect(parseFacetPanelPrefs('not json')).toEqual(fallback)
        expect(parseFacetPanelPrefs('[1]')).toEqual(fallback)
        expect(parseFacetPanelPrefs('{"open":"yes","width":"wide"}')).toEqual(fallback)
    })

    it('keeps a stored choice and clamps the width', () => {
        expect(parseFacetPanelPrefs('{"open":false,"width":30}')).toEqual({
            open: false,
            width: 30,
            search: 'contains',
        })
        expect(parseFacetPanelPrefs('{"search":"like"}').search).toBe('like')
        expect(parseFacetPanelPrefs('{"search":"regex"}').search, 'an unknown mode').toBe('contains')
        expect(parseFacetPanelPrefs('{"open":true,"width":99999}')).toMatchObject({
            open: true,
            width: facetPanelMaxWidth,
        })
        expect(clampFacetPanelWidth(Number.NaN)).toBe(facetPanelDefaultWidth)
    })
})

const at = (column: string, key?: string): sel.FacetRef => (key === undefined ? { column } : { column, key })

describe('the keys of a Map column', () => {
    const types = { attrs: 'Map(LowCardinality(String), String)', sizes: 'Map(String, UInt64)' }
    const column = { name: 'attrs', displayName: 'Attributes', type: types.attrs, byKey: true }
    const facet = (key: string) => ({ name: 'attrs', key, values: [], other: 0, truncated: false })

    it('come after the other columns', () => {
        const source = {
            time_column: 'ts',
            columns: {
                attrs: { display_name: '', type: types.attrs, facet: true },
                level: { display_name: '', type: 'String', facet: true },
            },
        } as unknown as Source
        expect(sourceFacetColumns(source)).toEqual([
            { name: 'level', displayName: 'level', type: 'String' },
            { name: 'attrs', displayName: 'attrs', type: types.attrs, byKey: true },
        ])
    })

    it('knows the type of the values', () => {
        expect(sel.mapValueType(types.attrs)).toBe('String')
        expect(sel.mapValueType('Map(FixedString(5), Decimal(10, 2))')).toBe('Decimal(10, 2)')
        expect(sel.mapValueType('map<varchar(10), int>')).toBe('int')
    })

    it('filters each key on its own, with a dot in its name too', () => {
        let s = sel.toggleFacetValue([], at('attrs', 'http.method'), 'GET')
        s = sel.toggleFacetValue(s, at('attrs', 'http.method'), 'POST')
        s = sel.excludeFacetValue(s, at('sizes', 'code'), '500')
        const method = formatKey(['attrs', 'http.method'])
        expect(sel.selectedFacetsQuery(s, types)).toBe(
            `(${method} = ${flyqlValue('GET')} or ${method} = ${flyqlValue('POST')}) and sizes.code != 500`,
        )
        expect(sel.onlyFacetValue(s, at('attrs', 'other'), 'x')).toHaveLength(4)
    })

    it('asks for the key when the value is empty: a row without it reads as empty too', () => {
        const s = sel.toggleFacetValue([], at('attrs', 'user'), '')
        expect(sel.selectedFacetsQuery(s, types)).toBe(`(attrs.user = ${flyqlValue('')} and attrs.user != null)`)
    })

    it('goes through the URL', () => {
        const s = sel.excludeFacetValue(sel.toggleFacetValue([], at('attrs', 'a.b'), 'x'), at('level'), 'info')
        expect(sel.readSelectedFacets(sel.writeSelectedFacets(s), new Set(['attrs', 'level']))).toEqual(s)
        expect(sel.readSelectedFacets('[["attrs","=","x",5]]', new Set(['attrs']))).toEqual([])
    })

    it('are found by the search and kept while a value of them is selected', () => {
        const loaded = [facet('http.method'), facet('user')]
        const picked = sel.toggleFacetValue([], at('attrs', 'gone'), 'x')
        const keys = (search: string) => sel.facetKeys(column, loaded, picked, search).map((k) => k.key)
        expect(keys('')).toEqual(['gone', 'http.method', 'user'])
        expect(keys('HTTP')).toEqual(['http.method'])
        expect(keys('attrib')).toEqual(['gone', 'http.method', 'user'])
        expect(sel.keysMatching([{ key: 'k10' }, { key: 'Trace_ID' }], ' trace ')).toEqual([{ key: 'Trace_ID' }])
        expect(['k10', 'k2', 'K1'].sort(sel.compareNames)).toEqual(['K1', 'k2', 'k10'])
        const many = Array.from({ length: 30 }, (_, i) => ({ key: `k${i}` }))
        const chosen = sel.toggleFacetValue([], at('attrs', 'k20'), 'x')
        expect(sel.visibleFacetKeys('attrs', many, chosen, false)).toHaveLength(sel.facetShownKeys + 1)
        expect(sel.visibleFacetKeys('attrs', many, chosen, true)).toHaveLength(30)
    })
})

describe('selected facets', () => {
    const q = (v: string) => flyqlValue(v)
    const types = { level: 'String', status: 'UInt16', 'k8s.pod': 'String' }

    it('includes on the first click and lets go on the second', () => {
        const once = sel.toggleFacetValue([], at('level'), 'info')
        expect(once).toEqual([{ column: 'level', operator: '=', value: 'info' }])
        expect(sel.facetValueState(once, at('level'), 'info')).toBe('included')
        expect(sel.toggleFacetValue(once, at('level'), 'info')).toEqual([])
    })

    it('lets go of an excluded value on a click', () => {
        const excluded = sel.excludeFacetValue([], at('level'), 'debug')
        expect(sel.facetValueState(excluded, at('level'), 'debug')).toBe('excluded')
        expect(sel.toggleFacetValue(excluded, at('level'), 'debug')).toEqual([])
    })

    it('turns an included value into an excluded one', () => {
        const next = sel.excludeFacetValue(sel.toggleFacetValue([], at('level'), 'info'), at('level'), 'info')
        expect(next).toEqual([{ column: 'level', operator: '!=', value: 'info' }])
    })

    it('keeps only one value of the column and the other columns as they are', () => {
        let s = sel.toggleFacetValue([], at('level'), 'info')
        s = sel.excludeFacetValue(s, at('level'), 'debug')
        s = sel.toggleFacetValue(s, at('status'), '500')
        expect(sel.onlyFacetValue(s, at('level'), 'warn')).toEqual([
            { column: 'status', operator: '=', value: '500' },
            { column: 'level', operator: '=', value: 'warn' },
        ])
    })

    it('joins included values with or, excluded ones and columns with and', () => {
        let s = sel.toggleFacetValue([], at('level'), 'info')
        s = sel.toggleFacetValue(s, at('level'), 'warn')
        s = sel.excludeFacetValue(s, at('status'), '500')
        s = sel.toggleFacetValue(s, at('k8s.pod'), null)
        expect(sel.selectedFacetsQuery(s, types)).toBe(
            `(level = ${q('info')} or level = ${q('warn')}) and status != 500 and ${formatKey(['k8s.pod'])} = null`,
        )
    })

    it('puts the main query in parentheses before the selected values', () => {
        const s = sel.toggleFacetValue([], at('level'), 'info')
        expect(sel.withSelectedFacets('a = 1 or b = 2', s, types)).toBe(`(a = 1 or b = 2) and level = ${q('info')}`)
        expect(sel.withSelectedFacets('', s, types)).toBe(`level = ${q('info')}`)
        expect(sel.withSelectedFacets('a = 1', [], types)).toBe('a = 1')
    })

    it('reads back what it writes', () => {
        let s = sel.toggleFacetValue([], at('level'), 'info')
        s = sel.excludeFacetValue(s, at('k8s.pod'), null)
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
        const s = sel.toggleFacetValue([], at('level'), 'fatal')
        expect(sel.selectedValuesMissing(s, at('level'), [{ value: 'info', count: 3 }], false)).toEqual([
            { value: 'fatal', count: 0 },
        ])
        expect(sel.selectedValuesMissing(s, at('level'), [], true)).toEqual([
            { value: 'fatal', count: 0, unknown: true },
        ])
        expect(sel.selectedValuesMissing(s, at('level'), [{ value: 'fatal', count: 1 }], true)).toEqual([])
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

describe('the search of a facet as a pattern', () => {
    const values = ['45858', '4558', 'x45858', 'PROD-a', '100%', 'a.b', 'two\nlines'].map((value) => ({
        value,
        count: 1,
    }))
    const found = (search: string) => sel.matchingFacetValues(values, search, 'like').map((v) => v.value)

    it('matches the whole value, in upper or lower case', () => {
        expect(found('45%58')).toEqual(['45858', '4558'])
        expect(found('45858')).toEqual(['45858'])
        expect(found('prod-_')).toEqual(['PROD-a'])
        expect(found('%line%')).toEqual(['two\nlines'])
    })

    it('takes an escaped wildcard and the signs of a regular expression as plain text', () => {
        expect(found('100\\%')).toEqual(['100%'])
        expect(found('a.b')).toEqual(['a.b'])
        expect(found('a_b')).toEqual(['a.b'])
        expect(found('[0-9]+')).toEqual([])
    })

    it('reads a backslash before any other character as itself, as FlyQL does', () => {
        const paths = ['a\\b', 'trail\\', 'back\\%'].map((value) => ({ value, count: 1 }))
        const like = (search: string) => sel.matchingFacetValues(paths, search, 'like').map((v) => v.value)
        expect(like('a\\b')).toEqual(['a\\b'])
        expect(like('trail\\')).toEqual(['trail\\'])
        expect(like('back\\\\%')).toEqual(['back\\%'])
    })

    it('is a plain search for a part of the value in the other mode', () => {
        expect(sel.matchingFacetValues(values, '5%').map((v) => v.value)).toEqual([])
        expect(sel.matchingFacetValues(values, '585').map((v) => v.value)).toEqual(['45858', 'x45858'])
    })
})

describe('the order of the facet columns', () => {
    const col = (name: string, displayName = name) => ({ name, displayName })

    it('puts the severity column first and the rest by name', () => {
        const columns = [col('b'), col('SeverityText', 'Level'), col('a10'), col('a2')]
        expect(sel.orderFacetColumns(columns, 'SeverityText').map((c) => c.name)).toEqual([
            'SeverityText',
            'a2',
            'a10',
            'b',
        ])
    })

    it('is by name only when the source has no severity column', () => {
        const columns = [col('b'), col('a')]
        expect(sel.orderFacetColumns(columns, undefined).map((c) => c.name)).toEqual(['a', 'b'])
        expect(columns.map((c) => c.name)).toEqual(['b', 'a'])
    })
})
