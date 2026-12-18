import { describe, expect, it } from 'vitest'

import type { Source } from '@/api/sources'
import {
    formatScopeSelection,
    isScopeColumn,
    joinScopeValues,
    missingScopeFields,
    parentSelection,
    scopeLabel,
    splitScopeValues,
} from './scopeSelection'

const source = {
    scope: [
        { column: 'Region', required: true, values: 'any' },
        { column: 'Namespace', required: false, values: 'any' },
    ],
} as unknown as Source

describe('scope fields', () => {
    it('names only the required fields without a value', () => {
        expect(missingScopeFields(source, {})).toEqual(['Region'])
        expect(missingScopeFields(source, { Region: ' , ' })).toEqual(['Region'])
        expect(missingScopeFields(source, { Region: 'eu' })).toEqual([])
    })

    it('reads the comma-joined value', () => {
        expect(splitScopeValues('a, b,')).toEqual(['a', 'b'])
        expect(splitScopeValues(undefined)).toEqual([])
    })

    it('keeps a comma and a backslash inside a value', () => {
        expect(splitScopeValues('eu\\, west,us')).toEqual(['eu, west', 'us'])
        expect(splitScopeValues('C:\\dir,tail\\')).toEqual(['C:\\dir', 'tail\\'])
        expect(joinScopeValues(['eu, west', 'us'])).toBe('eu\\, west,us')
        const odd = ['a\\', 'b,c', 'd\\,e', ',', '\\\\', 'мир 🙂']
        expect(splitScopeValues(joinScopeValues(odd))).toEqual(odd)
    })

    it('knows the columns the scope owns', () => {
        expect(isScopeColumn(source, 'Region')).toBe(true)
        expect(isScopeColumn(source, 'Body')).toBe(false)
        expect(isScopeColumn({} as Source, 'Region')).toBe(false)
    })

    it('spells the selection in one line', () => {
        expect(formatScopeSelection(source, {})).toBe('everything')
        expect(formatScopeSelection(source, { Region: 'eu' })).toBe('eu / *')
        expect(formatScopeSelection(source, { Region: 'eu,us', Namespace: 'ns-1' })).toBe('eu +1 / ns-1')
    })

    it('passes on the choice of every field above, and only of those', () => {
        const chain = {
            scope: [
                { column: 'a' },
                { column: 'b', depends_on: 'a' },
                { column: 'c', depends_on: 'b' },
                { column: 'd' },
            ],
        } as unknown as Source
        expect(parentSelection(chain, chain.scope[2], { a: '1', b: '', c: '3', d: '4' })).toEqual({ a: '1' })
        expect(parentSelection(chain, chain.scope[0], { a: '1', b: '2' })).toEqual({})
    })

    it('names a field by its display name', () => {
        const named = {
            columns: { region: { display_name: 'Cloud region' }, ns: { display_name: '' } },
        } as unknown as Source
        expect(scopeLabel(named, 'region')).toBe('Cloud region')
        expect(scopeLabel(named, 'ns')).toBe('Ns')
    })
})
