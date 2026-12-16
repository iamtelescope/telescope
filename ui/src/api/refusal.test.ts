import { describe, expect, it } from 'vitest'

import type { Validation } from './http'
import { fieldMessage, unshownRefusals } from './refusal'

const refused = (fields: Record<string, string>, non_field: string[] = []): Validation => ({
    result: false,
    fields,
    columns: fields,
    non_field,
})

describe('unshownRefusals', () => {
    it('leaves out only what the form shows', () => {
        const validation = refused({ name: 'name is required', data: 'invalid shape' }, ['try again'])
        expect(unshownRefusals(validation, ['name'])).toEqual(['try again', 'data: invalid shape'])
        expect(unshownRefusals(validation)).toEqual(['try again', 'name is required', 'data: invalid shape'])
    })

    it('is empty when every message is on a field, or when nothing was refused', () => {
        expect(unshownRefusals(refused({ name: 'name is required' }), ['name'])).toEqual([])
        expect(unshownRefusals({ ...refused({}), result: true })).toEqual([])
    })

    it('never says nothing about a refusal without a reason', () => {
        expect(unshownRefusals(refused({}))).toHaveLength(1)
    })
})

describe('fieldMessage', () => {
    it('names the field only when the message does not', () => {
        expect(fieldMessage('port', 'port is required')).toBe('port is required')
        expect(fieldMessage('port', 'must be a number')).toBe('port: must be a number')
    })
})
