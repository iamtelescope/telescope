import { describe, expect, it } from 'vitest'

import { timeAxisFormat, timeAxisLabels } from './histogramAxis'

const MINUTE = 60_000
const HOUR = 60 * MINUTE
const DAY = 24 * HOUR

describe('timeAxisFormat', () => {
    it.each([
        [400 * DAY, 'yyyy MMM'],
        [30 * DAY, 'MMM'],
        [DAY, 'MMM dd'],
        [3 * HOUR, 'HH:mm'],
        [MINUTE, 'HH:mm'],
        [5_000, 'HH:mm:ss'],
        [10, 'HH:mm:ss.SSS'],
    ])('a step of %d ms reads as %s', (step, format) => {
        expect(timeAxisFormat(step)).toBe(format)
    })
})

describe('timeAxisLabels', () => {
    it('reads the ticks in the given zone', () => {
        const at = Date.UTC(2026, 11, 18, 10, 30)
        const labels = timeAxisLabels('Asia/Tokyo')(null, [at, at + HOUR], 0, 50, HOUR)
        expect(labels).toEqual(['19:30', '20:30'])
    })

    it('shows the date when the ticks are days apart', () => {
        const at = Date.UTC(2026, 11, 18, 12)
        expect(timeAxisLabels('UTC')(null, [at], 0, 50, DAY)).toEqual(['Dec 18'])
    })
})
