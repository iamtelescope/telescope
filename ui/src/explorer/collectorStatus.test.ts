import { describe, expect, it } from 'vitest'

import { collectorStopped, sinceText } from './collectorStatus'

const agoISO = (seconds: number) => new Date(Date.now() - seconds * 1000).toISOString()

describe('sinceText', () => {
    it('rounds down to the coarsest unit that is still true', () => {
        expect(sinceText(agoISO(30))).toBe('less than two minutes ago')
        expect(sinceText(agoISO(60 * 7))).toBe('7 minutes ago')
        expect(sinceText(agoISO(60 * 60))).toBe('an hour ago')
        expect(sinceText(agoISO(60 * 60 * 5))).toBe('5 hours ago')
        expect(sinceText(agoISO(60 * 60 * 24))).toBe('a day ago')
        expect(sinceText(agoISO(60 * 60 * 24 * 3))).toBe('3 days ago')
    })

    /*
     * A collector that has never reported, an unparseable timestamp, and a
     * clock skewed into the future all mean the same thing to the reader:
     * nobody knows. None of them may render "NaN minutes ago".
     */
    it('degrades to a vague answer rather than a broken one', () => {
        expect(sinceText(undefined)).toBe('a while ago')
        expect(sinceText('not a date')).toBe('a while ago')
        expect(sinceText(new Date(Date.now() + 60_000).toISOString())).toBe('a while ago')
    })
})

describe('collectorStopped', () => {
    it('is true for anything but a running collector', () => {
        expect(collectorStopped({ collector: 'running' } as never)).toBe(false)
        expect(collectorStopped({ collector: 'stale' } as never)).toBe(true)
        expect(collectorStopped({ collector: 'absent' } as never)).toBe(true)
    })
})

describe('collectorStopped with an unreadable lease', () => {
    /*
     * A lease the server could not read is reported as `unknown`, not as
     * `running` -- reporting a live collector during a database failure is the
     * reassuring answer at exactly the moment this status is being consulted.
     *
     * Treating it as stopped here is the conservative reading: the banner is
     * shown, and its own wording says the status is unknown rather than
     * claiming nothing is collecting.
     */
    it('treats an unknown collector as not running', () => {
        expect(collectorStopped({ collector: 'unknown' } as never)).toBe(true)
    })
})
