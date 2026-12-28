import { describe, expect, it } from 'vitest'

import type { Source } from '@/api/sources'
import { validateFlyqlInputs } from './flyqlValidator'

const column = (type: string) => ({
    display_name: '',
    type,
    values: '',
    autocomplete: false,
    suggest: false,
    jsonstring: false,
    group_by: false,
    facet: false,
    description: '',
})

const source = {
    kind: 'clickhouse',
    columns: { message: column('String'), labels: column('Map(String, String)') },
} as unknown as Source

const codes = (query: string, columns = '') =>
    validateFlyqlInputs(source, { query, columns }).diagnostics.map((d) => d.code)

describe('type casts', () => {
    it.each(['labels.status|int >= 500', 'labels.size|tofloat < 1.5', 'message|int = null', 'message|len in [1, 2]'])(
        'takes %s',
        (query) => {
            expect(codes(query)).toEqual([])
        },
    )

    it('takes a cast in the columns', () => {
        expect(codes('', 'labels.status|int as status')).toEqual([])
    })

    it('refuses a text where the cast gives a number', () => {
        expect(codes("labels.status|int = 'abc'")).toEqual(['invalid_number_literal'])
    })
})
