import { describe, expect, it } from 'vitest'

import { describeMoment, relativeTime } from './datetime'

const now = Date.parse('2026-03-10T12:00:00Z')

describe('relativeTime', () => {
    it('reads backwards and forwards', () => {
        expect(relativeTime('2026-03-10T09:00:00Z', now)).toBe('3 hours ago')
        expect(relativeTime('2026-03-12T12:00:00Z', now)).toBe('in 2 days')
    })

    it('is empty for a value that is not a time', () => {
        expect(relativeTime('soon', now)).toBe('')
    })
})

describe('describeMoment', () => {
    it('gives the distance, UTC and the named zone', () => {
        expect(describeMoment('2026-03-10T09:00:00Z', now, 'Asia/Tokyo')).toEqual([
            '3 hours ago',
            '2026-03-10 09:00:00 UTC',
            '2026-03-10 18:00:00 Asia/Tokyo',
        ])
    })

    it('follows the zone over a day and a clock change', () => {
        expect(describeMoment('2026-07-01T23:30:00Z', now, 'Europe/Berlin')[2]).toBe(
            '2026-07-02 01:30:00 Europe/Berlin',
        )
        expect(describeMoment('2026-01-01T23:30:00Z', now, 'Europe/Berlin')[2]).toBe(
            '2026-01-02 00:30:00 Europe/Berlin',
        )
    })

    it('does not give UTC twice', () => {
        for (const zone of ['UTC', 'Etc/UTC', 'GMT']) {
            expect(describeMoment('2026-03-10T09:00:00Z', now, zone)).toEqual([
                '3 hours ago',
                '2026-03-10 09:00:00 UTC',
            ])
        }
        expect(describeMoment('2026-03-10T09:00:00Z', now, 'Europe/London')).toHaveLength(3)
    })

    it('has nothing to say about a value that is not a time', () => {
        expect(describeMoment('', now, 'UTC')).toEqual([])
    })
})
