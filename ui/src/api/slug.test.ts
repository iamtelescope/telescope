import { describe, expect, it } from 'vitest'

import { SLUG_PATTERN, slugError, slugify } from '@/api/slug'

describe('SLUG_PATTERN', () => {
    it('takes the server format', () => {
        for (const ok of ['a', 'new', 'nginx', 'clickhouse-prod', 'a1', 'x' + 'y'.repeat(62)]) {
            expect(SLUG_PATTERN.test(ok), ok).toBe(true)
        }
    })

    it('refuses everything else', () => {
        for (const bad of ['Nginx', 'my_source', '1abc', 'abc-', '-abc', '-', 'a b', 'x' + 'y'.repeat(63)]) {
            expect(SLUG_PATTERN.test(bad), bad).toBe(false)
        }
    })
})

describe('slugify', () => {
    it('builds a slug the way the server does', () => {
        expect(slugify('ClickHouse Prod')).toBe('clickhouse-prod')
        expect(slugify('  my_source  ')).toBe('my-source')
        expect(slugify('2024 report')).toBe('report')
        expect(slugify('Логи nginx')).toBe('nginx')
        expect(slugify('trailing!!!')).toBe('trailing')
        expect(slugify('a'.repeat(62) + ' b')).toBe('a'.repeat(62))
    })

    it('can leave nothing, for the server to fill', () => {
        expect(slugify('Логи')).toBe('')
        expect(slugify('123')).toBe('')
    })

    it('always yields a valid slug or nothing', () => {
        for (const name of ['Web 01', '--x--', 'Ünïcode Name', '9 lives', 'a'.repeat(100)]) {
            const slug = slugify(name)
            expect(slug === '' || SLUG_PATTERN.test(slug), `${name} -> ${slug}`).toBe(true)
        }
    })
})

describe('slugError', () => {
    it('is silent while empty and on a valid slug', () => {
        expect(slugError('')).toBe('')
        expect(slugError('ok')).toBe('')
        expect(slugError('Not_OK')).not.toBe('')
    })
})
