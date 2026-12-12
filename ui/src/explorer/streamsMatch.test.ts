import { describe, expect, it } from 'vitest'

import { exceedsLimit, formatMatch, formatStreams, isNoisyMatch, matchWarning } from './streamsMatch'

const match = (pods: number, streams: number) => ({ pods, streams })

describe('formatStreams / formatMatch', () => {
    it('names the unit and pluralises it', () => {
        expect(formatStreams(match(1, 1))).toBe('1 stream')
        expect(formatStreams(match(3, 12))).toBe('12 streams')
        expect(formatMatch(match(1, 1))).toBe('1 pod · 1 stream')
        expect(formatMatch(match(4, 9))).toBe('4 pods · 9 streams')
    })

    // Nothing has arrived yet, which is a different thing from a match of zero.
    it('says nothing rather than zero before an answer arrives', () => {
        expect(formatStreams(null)).toBe('…')
        expect(formatMatch(null)).toBe('matching…')
    })
})

describe('exceedsLimit', () => {
    /*
     * The server refuses "above the limit", not "at" it, so the warning has to
     * fire in exactly the same place -- a UI that goes red one stream early
     * tells people to narrow a scope that would have run.
     */
    it('is false at the limit and true above it', () => {
        expect(exceedsLimit(match(1, 50), 50)).toBe(false)
        expect(exceedsLimit(match(1, 51), 50)).toBe(true)
    })

    it('is false without a limit or without an answer', () => {
        expect(exceedsLimit(match(1, 5000), 0)).toBe(false)
        expect(exceedsLimit(null, 50)).toBe(false)
    })
})

describe('matchWarning', () => {
    it('says nothing about an ordinary match', () => {
        expect(matchWarning(match(2, 4), '', 50)).toBe('')
    })

    it('warns once the match is large', () => {
        expect(matchWarning(match(40, 90), '', 500)).toBe('40 pods, 90 containers - one connection each')
    })

    // Over the ceiling the message stops being advice about cost: this query
    // will be refused, and saying so beats letting Execute be the messenger.
    it('names the ceiling once it is crossed', () => {
        expect(matchWarning(match(400, 900), '', 50)).toBe(
            "900 containers - above this source's limit of 50, unless the query narrows them",
        )
    })

    it('reports an error ahead of anything else', () => {
        expect(matchWarning(match(400, 900), 'boom', 50)).toBe('boom')
    })

    it('says nothing before an answer arrives', () => {
        expect(matchWarning(null, '', 50)).toBe('')
    })
})

describe('isNoisyMatch', () => {
    it('turns on above ten pods', () => {
        expect(isNoisyMatch(match(10, 10))).toBe(false)
        expect(isNoisyMatch(match(11, 11))).toBe(true)
        expect(isNoisyMatch(null)).toBe(false)
    })
})
