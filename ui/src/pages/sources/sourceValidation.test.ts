import { readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'

import { describe, expect, it } from 'vitest'

import type { ColumnDraft } from '@/api/sources'
import { isFacetable } from './columnTypes'
import { emptyDraft, type SourceDraft } from './sourceDraft'
import { canBeFacet, fieldOfDraftKey, stepOfErrors, validateStep, withoutImpossibleFacets } from './sourceValidation'

const column = (name: string, type: string, patch: Partial<ColumnDraft> = {}): ColumnDraft => ({
    name,
    type,
    display_name: '',
    values: '',
    autocomplete: false,
    suggest: false,
    jsonstring: false,
    group_by: false,
    facet: false,
    description: '',
    ...patch,
})

const draft = (patch: Partial<SourceDraft> = {}): SourceDraft => ({
    ...emptyDraft(),
    kind: 'clickhouse',
    connectionSlug: 'ch',
    database: 'logs',
    table: 'otel',
    columns: [column('ts', 'DateTime64(9)'), column('level', 'String'), column('attrs', 'Map(String, String)')],
    timeColumn: 'ts',
    defaultChosenColumns: 'level',
    name: 'Logs',
    ...patch,
})

const steps = ['connection', 'columns', 'settings', 'naming'] as const
const withColumn = (c: ColumnDraft) => draft({ columns: [...draft().columns.filter((x) => x.name !== c.name), c] })

describe('isFacetable', () => {
    const cases = JSON.parse(
        readFileSync(fileURLToPath(new URL('../../../../tests-data/facets/facetable.json', import.meta.url)), 'utf-8'),
    ) as { type: string; jsonstring: boolean; facetable: boolean }[]
    it.each(cases)('follows the server: $type, jsonstring $jsonstring', ({ type, jsonstring, facetable }) => {
        expect(isFacetable(type, jsonstring)).toBe(facetable)
    })
})

describe('the facet flag', () => {
    const flags = (d: SourceDraft) =>
        withoutImpossibleFacets(d)
            .columns.filter((c) => c.facet)
            .map((c) => c.name)

    it('is offered only where the server takes it', () => {
        expect(canBeFacet(column('level', 'String'), draft())).toBe(true)
        expect(canBeFacet(column('attrs', 'Map(String, String)'), draft())).toBe(true)
        expect(canBeFacet(column('ts', 'DateTime64(9)'), draft())).toBe(false)
        expect(canBeFacet(column('time', 'datetime'), draft({ kind: 'docker' }))).toBe(false)
        expect(canBeFacet(column('body', 'String', { jsonstring: true }), draft())).toBe(false)
        expect(canBeFacet(column('', ''), draft({ timeColumn: '' }))).toBe(true)
    })

    it('goes when the column becomes JSON or the time column, and stays on the others', () => {
        const level = column('level', 'String', { facet: true })
        expect(flags(withColumn(level))).toEqual(['level'])
        expect(flags(withColumn({ ...level, jsonstring: true }))).toEqual([])
        expect(flags({ ...withColumn(level), timeColumn: 'level' })).toEqual([])
        const same = withColumn(level)
        expect(withoutImpossibleFacets(same)).toBe(same)
    })
})

describe('validateStep', () => {
    it('lets a good draft through every step', () => {
        for (const step of steps) {
            expect(validateStep(step, draft(), false), step).toEqual({})
        }
    })

    it('stops at Columns without columns, names or types, and on a name used twice', () => {
        expect(validateStep('columns', draft({ columns: [] }), false).columns).toBe('Add at least one column')
        expect(validateStep('columns', draft({ columns: [column('a', '')] }), false).columns).toContain('a type')
        const twice = draft({ columns: [column('a', 'String'), column('a', 'String')] })
        expect(validateStep('columns', twice, false).columns).toBe('Duplicate names: a')
    })

    it('stops at Settings on a column that is gone or has another type now', () => {
        const gone = draft({ timeColumn: 'at', dateColumn: 'day', severityColumn: 'sev', defaultChosenColumns: ' , ' })
        expect(Object.keys(validateStep('settings', gone, false)).sort()).toEqual([
            'date_column',
            'default_chosen_columns',
            'severity_column',
            'time_column',
        ])
        expect(validateStep('settings', draft({ timeColumn: 'level' }), false).time_column).toContain('time type')
    })

    it('stops at Settings on an empty severity rule, counted from one', () => {
        const docker = draft({
            kind: 'docker',
            timeColumn: 'time',
            severityRules: {
                extract: [
                    { type: 'json', path: ['level'] },
                    { type: 'regex', pattern: '' },
                ],
                remap: [],
            },
        })
        expect(validateStep('settings', docker, false).severity_rules).toBe('Extraction rule 2 needs a regex pattern')
    })

    it('stops at Connection on a timeout in the settings and on too many streams', () => {
        const settings = draft({ settings: 'use_query_cache = 1, MAX_EXECUTION_TIME = 5' })
        expect(validateStep('connection', settings, false).settings).toContain('max_execution_time')
        expect(validateStep('connection', draft({ settings: 'my_max_execution_time = 5' }), false)).toEqual({})
        const kube = draft({ kind: 'kubernetes', maxStreams: '100001' })
        expect(validateStep('connection', kube, false).max_streams).toContain('100000')
    })
})

describe('the errors of a refused save', () => {
    it('open the earliest step that owns one, `data` included', () => {
        expect(stepOfErrors({ name: 'x', columns: 'y' })).toBe('columns')
        expect(stepOfErrors({ data: 'x' })).toBe('connection')
        expect(stepOfErrors({ kind: 'x' })).toBeNull()
    })

    it('are cleared by a change of the same field', () => {
        expect(fieldOfDraftKey('timeColumn')).toBe('time_column')
        expect(fieldOfDraftKey('connectionSlug')).toBe('connection')
        expect(fieldOfDraftKey('columns')).toBe('columns')
    })
})
