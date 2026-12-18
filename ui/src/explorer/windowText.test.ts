import { describe, expect, it } from 'vitest'

import { formatRoughSpan, formatSpan, formatTook } from './windowText'

describe('formatSpan', () => {
    it('reads in days, hours, minutes and seconds', () => {
        const minute = 60_000
        expect(formatSpan(30 * minute)).toBe('30 m')
        expect(formatSpan(90 * minute)).toBe('1 h 30 m')
        expect(formatSpan(2430 * minute)).toBe('1 d 16 h 30 m')
        expect(formatSpan(66 * 60 * minute)).toBe('2 d 18 h')
        expect(formatSpan(90_400)).toBe('1 m 30 s')
        expect(formatSpan(300)).toBe('< 1 s')
    })
})

describe('formatTook', () => {
    it('reads in milliseconds below a second', () => {
        expect(formatTook(0.2)).toBe('1 ms')
        expect(formatTook(40.4)).toBe('40 ms')
        expect(formatTook(999.4)).toBe('999 ms')
        expect(formatTook(999.6)).toBe('1.0 s')
        expect(formatTook(1234)).toBe('1.2 s')
    })
})

describe('formatRoughSpan', () => {
    it('keeps the two largest units and rounds the second', () => {
        const second = 1000
        const hour = 3600 * second
        expect(formatRoughSpan(3 * hour + 15 * 60 * second + 7 * second)).toBe('3 h 15 m')
        expect(formatRoughSpan(3 * hour + 59 * 60 * second + 40 * second)).toBe('4 h')
        expect(formatRoughSpan(24 * hour)).toBe('1 d')
        expect(formatRoughSpan(26 * hour + 40 * 60 * second)).toBe('1 d 3 h')
        expect(formatRoughSpan(90 * second)).toBe('1 m 30 s')
        expect(formatRoughSpan(42 * second)).toBe('42 s')
        expect(formatRoughSpan(300)).toBe('< 1 s')
    })
})
