import { describe, expect, it } from 'vitest'

import { columnsToDrafts, draftsToColumns } from './sources'

describe('column descriptions', () => {
    it('travel both ways, trimmed on the way out', () => {
        const drafts = columnsToDrafts({
            body: {
                display_name: '',
                type: 'String',
                values: '',
                autocomplete: false,
                suggest: true,
                jsonstring: false,
                group_by: false,
                description: 'The log line',
            },
        })
        expect(drafts[0].description).toBe('The log line')
        drafts[0].description = '  As written\n'
        expect(draftsToColumns(drafts).body.description).toBe('As written')
    })

    it('read as empty from a source saved before they existed', () => {
        const drafts = columnsToDrafts({
            ts: { type: 'DateTime' } as never,
        })
        expect(drafts[0].description).toBe('')
    })
})
