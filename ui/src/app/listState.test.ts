import { describe, expect, it } from 'vitest'

import { DEFAULT_PAGE_SIZE } from '@/api/listing'
import {
    MAX_PAGE,
    lastPage,
    listParamsFor,
    pageForNewSize,
    parseListState,
    parsePageSize,
    writeListState,
} from './listState'

const defaults = { sort: 'name', order: 'asc' as const, sortKeys: ['name', 'slug', 'kind'], size: DEFAULT_PAGE_SIZE }

describe('parseListState', () => {
    it('falls back to defaults for an empty query', () => {
        expect(parseListState(new URLSearchParams(), defaults)).toEqual({
            q: '',
            page: 1,
            sort: 'name',
            order: 'asc',
            size: DEFAULT_PAGE_SIZE,
        })
    })

    it('reads every field', () => {
        const params = new URLSearchParams('q=prod&page=3&sort=slug&order=desc&size=50')
        expect(parseListState(params, defaults)).toEqual({ q: 'prod', page: 3, sort: 'slug', order: 'desc', size: 50 })
    })

    it('takes the size from the URL over the remembered one', () => {
        const remembered = { ...defaults, size: 100 }
        expect(parseListState(new URLSearchParams('size=5'), remembered).size).toBe(5)
        expect(parseListState(new URLSearchParams(), remembered).size).toBe(100)
    })

    it('drops a size the selector does not offer', () => {
        expect(parseListState(new URLSearchParams('size=7'), defaults).size).toBe(DEFAULT_PAGE_SIZE)
        expect(parseListState(new URLSearchParams('size=1000'), defaults).size).toBe(DEFAULT_PAGE_SIZE)
        expect(parseListState(new URLSearchParams('size=abc'), defaults).size).toBe(DEFAULT_PAGE_SIZE)
    })

    it('ignores a malformed page and order', () => {
        const params = new URLSearchParams('page=-2&order=sideways')
        expect(parseListState(params, defaults)).toMatchObject({ page: 1, order: 'asc' })
        expect(parseListState(new URLSearchParams('page=abc'), defaults).page).toBe(1)
        expect(parseListState(new URLSearchParams('page=2.5'), defaults).page).toBe(1)
        expect(parseListState(new URLSearchParams('page=3abc'), defaults).page).toBe(1)
    })

    it('drops a sort key the endpoint does not accept', () => {
        expect(parseListState(new URLSearchParams('sort=bogus'), defaults).sort).toBe('name')
        expect(parseListState(new URLSearchParams('sort=description'), defaults).sort).toBe('name')
    })

    it('drops a page too large to be an offset', () => {
        expect(parseListState(new URLSearchParams(`page=${MAX_PAGE}`), defaults).page).toBe(MAX_PAGE)
        expect(parseListState(new URLSearchParams(`page=${MAX_PAGE + 1}`), defaults).page).toBe(1)
        expect(parseListState(new URLSearchParams('page=100000000000000000000'), defaults).page).toBe(1)
    })
})

describe('writeListState', () => {
    const first = { q: '', page: 1, sort: 'name', order: 'asc' as const, size: DEFAULT_PAGE_SIZE }

    it('leaves defaults out of the URL', () => {
        expect(writeListState(new URLSearchParams(), first, defaults).toString()).toBe('')
    })

    it('writes the size past page 1, even the default one', () => {
        const next = writeListState(new URLSearchParams(), { ...first, page: 2 }, defaults)
        expect(next.get('size')).toBe(String(DEFAULT_PAGE_SIZE))
    })

    it('writes a non-default size on page 1', () => {
        expect(writeListState(new URLSearchParams(), { ...first, size: 100 }, defaults).get('size')).toBe('100')
    })

    it('keeps parameters that are not the list’s', () => {
        const next = writeListState(
            new URLSearchParams('tab=access&page=4'),
            { q: 'x', page: 2, sort: 'kind', order: 'desc', size: 50 },
            defaults,
        )
        expect(Object.fromEntries(next)).toEqual({
            tab: 'access',
            q: 'x',
            page: '2',
            sort: 'kind',
            order: 'desc',
            size: '50',
        })
    })

    it('round-trips through parse', () => {
        const state = { q: 'a b', page: 5, sort: 'slug', order: 'desc' as const, size: 200 }
        expect(parseListState(writeListState(new URLSearchParams(), state, defaults), defaults)).toEqual(state)
    })

    it('keeps a linked size when stepping back to page 1', () => {
        const remembered = { ...defaults, size: 100 }
        const linked = parseListState(new URLSearchParams('page=2&size=25'), remembered)
        const back = writeListState(new URLSearchParams('page=2&size=25'), { ...linked, page: 1 }, remembered)
        expect(parseListState(back, remembered).size).toBe(25)
    })

    it('a shared page link opens the same rows whatever the recipient remembers', () => {
        const sender = { ...defaults, size: DEFAULT_PAGE_SIZE }
        const link = writeListState(new URLSearchParams(), { ...first, page: 2 }, sender)
        const recipient = { ...defaults, size: 100 }
        expect(listParamsFor(parseListState(link, recipient))).toMatchObject({
            limit: DEFAULT_PAGE_SIZE,
            offset: DEFAULT_PAGE_SIZE,
        })
    })
})

describe('listParamsFor', () => {
    it('turns the page into an offset', () => {
        expect(listParamsFor({ q: '', page: 3, sort: 'name', order: 'asc', size: 50 })).toEqual({
            limit: 50,
            offset: 100,
            q: undefined,
            sort: 'name',
            order: 'asc',
        })
    })
})

describe('lastPage', () => {
    it('is 1 for an empty list and rounds up otherwise', () => {
        expect(lastPage(0, 50)).toBe(1)
        expect(lastPage(50, 50)).toBe(1)
        expect(lastPage(51, 50)).toBe(2)
    })
})

describe('parsePageSize', () => {
    it('accepts an offered size and falls back otherwise', () => {
        expect(parsePageSize('100')).toBe(100)
        expect(parsePageSize('5')).toBe(5)
        expect(parsePageSize('200')).toBe(200)
        expect(parsePageSize(null)).toBe(DEFAULT_PAGE_SIZE)
        expect(parsePageSize('2')).toBe(DEFAULT_PAGE_SIZE)
        expect(parsePageSize('abc')).toBe(DEFAULT_PAGE_SIZE)
    })
})

describe('pageForNewSize', () => {
    it('keeps the first visible row on screen', () => {
        // rows 51-75 at 25 per page; at 50 per page row 51 is on page 2
        expect(pageForNewSize(3, 25, 50)).toBe(2)
        // rows 101-150 at 50 per page; at 25 per page row 101 is on page 5
        expect(pageForNewSize(3, 50, 25)).toBe(5)
        expect(pageForNewSize(1, 50, 100)).toBe(1)
    })
})
