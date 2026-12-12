import { describe, expect, it } from 'vitest'

import { getNiceRangeText, resolveBound } from './datetimeRanges'

const NOW = Date.UTC(2026, 10, 28, 12, 0, 0)

describe('resolveBound', () => {
    it('keeps an instant and resolves a relative bound against now', () => {
        expect(resolveBound(1234, NOW)).toBe(1234)
        expect(resolveBound('now', NOW)).toBe(NOW)
        expect(resolveBound('now-15m', NOW)).toBe(NOW - 15 * 60_000)
        expect(resolveBound('now-7d', NOW)).toBe(NOW - 7 * 86_400_000)
    })

    it('refuses anything else', () => {
        expect(resolveBound('yesterday', NOW)).toBeNull()
        expect(resolveBound('now-7w', NOW)).toBeNull()
    })
})

describe('getNiceRangeText', () => {
    it('names a preset from the list it is given', () => {
        const presets = [{ label: 'Last 7 days', from: 'now-7d', to: 'now' }]
        expect(getNiceRangeText('now-7d', 'now', 'UTC', presets)).toBe('Last 7 days')
        expect(getNiceRangeText('now-7d', 'now', 'UTC')).toBe('now-7d - now')
    })
})
