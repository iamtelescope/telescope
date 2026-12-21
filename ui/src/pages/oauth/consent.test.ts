import { describe, expect, it } from 'vitest'

import type { ConsentPermission, ConsentSet } from '@/api/oauth'
import {
    clientHost,
    defaultUntil,
    describeReach,
    draftFromConnection,
    draftProblem,
    durationLabel,
    grantFor,
    groupPermissions,
    isFramed,
    keepChoice,
    NO_END,
    untilChoices,
    untilFor,
    type GrantDraft,
} from './consent'

const HOUR = 3600
const DAY = 24 * HOUR

const permission = (kind: ConsentPermission['kind'], name: string, extra: Partial<ConsentPermission> = {}) => ({
    kind,
    name,
    description: '',
    dangerous: false,
    optional: false,
    missing: false,
    ...extra,
})

const explore: ConsentSet = {
    name: 'explore',
    needs_until: false,
    picks_sources: true,
    permissions: [permission('source', 'read'), permission('source', 'use')],
}

const manage: ConsentSet = {
    name: 'manage',
    needs_until: true,
    picks_sources: false,
    permissions: [
        permission('source', 'read'),
        permission('source', 'edit', { dangerous: true }),
        permission('source', 'raw_query', { dangerous: true, optional: true }),
        permission('connection', 'read'),
        permission('global', 'global_create_source'),
    ],
}

const draft = (patch: Partial<GrantDraft> = {}): GrantDraft => ({
    name: '',
    set: 'explore',
    rawQuery: false,
    chosen: false,
    sources: [],
    until: NO_END,
    ...patch,
})

describe('durationLabel', () => {
    it('reads hours below two days and whole days above', () => {
        expect(durationLabel(HOUR)).toBe('1 hour')
        expect(durationLabel(8 * HOUR)).toBe('8 hours')
        expect(durationLabel(DAY)).toBe('24 hours')
        expect(durationLabel(7 * DAY)).toBe('7 days')
        expect(durationLabel(36 * HOUR)).toBe('36 hours')
    })
})

describe('untilChoices', () => {
    it('offers no end only to a set that does not need one', () => {
        expect(untilChoices(explore, 7 * DAY)[0]).toEqual({ value: NO_END, content: 'No end' })
        expect(untilChoices(manage, 7 * DAY).map((c) => c.value)).not.toContain(NO_END)
    })

    it('stops a set that needs an end at the ceiling', () => {
        expect(untilChoices(manage, 7 * DAY).map((c) => c.content)).toEqual(['1 hour', '8 hours', '24 hours', '7 days'])
    })

    it('offers every usual length under the default ceiling of 30 days', () => {
        expect(untilChoices(manage, 30 * DAY).map((c) => c.content)).toEqual([
            '1 hour',
            '8 hours',
            '24 hours',
            '7 days',
            '30 days',
        ])
    })

    it('offers a year when the ceiling is a year', () => {
        expect(untilChoices(manage, 365 * DAY).map((c) => c.content)).toEqual([
            '1 hour',
            '8 hours',
            '24 hours',
            '7 days',
            '30 days',
            '365 days',
        ])
    })

    it('offers the ceiling itself when it is not a usual length', () => {
        expect(untilChoices(manage, 3 * DAY).map((c) => c.content)).toEqual(['1 hour', '8 hours', '24 hours', '3 days'])
    })

    it('does not hold a set without a needed end under the ceiling', () => {
        expect(untilChoices(explore, HOUR).map((c) => c.content)).toContain('30 days')
    })
})

describe('defaultUntil', () => {
    it('is no end where that is allowed', () => {
        expect(defaultUntil(explore, DAY, 7 * DAY)).toBe(NO_END)
    })

    it("is the server's default for a set that needs an end", () => {
        expect(defaultUntil(manage, DAY, 7 * DAY)).toBe(String(DAY))
        expect(defaultUntil(manage, DAY, 30 * DAY)).toBe(String(DAY))
    })

    it('is held under a ceiling shorter than the default', () => {
        expect(defaultUntil(manage, DAY, 8 * HOUR)).toBe(String(8 * HOUR))
        expect(defaultUntil(manage, DAY, 2 * HOUR)).toBe(String(2 * HOUR))
    })
})

describe('untilFor', () => {
    const now = Date.UTC(2026, 0, 1)

    it('sends no end for the no-end choice', () => {
        expect(untilFor(NO_END, now)).toBeUndefined()
    })

    it('lands a minute inside the chosen length, so the ceiling is never passed', () => {
        expect(untilFor(String(DAY), now)).toBe('2026-01-01T23:59:00.000Z')
    })
})

describe('keepChoice', () => {
    it('sends the end the connection already has, unchanged', () => {
        const choice = keepChoice('2026-03-01T10:00:00Z', (iso) => `<${iso}>`)
        expect(choice.content).toBe('Keep: <2026-03-01T10:00:00Z>')
        expect(untilFor(choice.value, Date.parse('2026-01-01T00:00:00Z'))).toBe('2026-03-01T10:00:00Z')
        expect(draftProblem(draft({ set: 'manage', until: choice.value }), manage)).toBe('')
    })
})

describe('draftProblem', () => {
    it('asks for a set where none is chosen in advance', () => {
        expect(draftProblem(draft({ set: '' }), explore)).toBe('Choose what it may do.')
    })
})

describe('describeReach', () => {
    it('names every permission of a full sign-in', () => {
        expect(describeReach({ set: 'full', scopes: [] })).toBe('Everything you can do')
    })
})

describe('draftFromConnection', () => {
    const connection = (patch: object = {}) => ({
        slug: 'agent',
        name: 'Agent',
        client_id: 'telescope-mcp',
        builtin: true,
        cli: false,
        set: 'explore' as const,
        scopes: [{ kind: 'source' as const, object: null, permissions: ['read', 'use'] }],
        created_at: '2026-01-01T00:00:00Z',
        last_used_at: null,
        expires_at: null,
        refresh_expires_at: null,
        ...patch,
    })

    it('reads all sources and no end', () => {
        expect(draftFromConnection(connection())).toEqual({
            name: 'Agent',
            set: 'explore',
            rawQuery: false,
            chosen: false,
            sources: [],
            until: NO_END,
        })
    })

    it('reads the chosen sources, raw SQL and the end to keep', () => {
        const got = draftFromConnection(
            connection({
                set: 'manage',
                expires_at: '2026-03-01T10:00:00Z',
                scopes: [
                    { kind: 'source', object: { slug: 'nginx', name: 'Nginx' }, permissions: ['read', 'raw_query'] },
                    { kind: 'source', object: { slug: 'app', name: 'App' }, permissions: ['read', 'raw_query'] },
                    { kind: 'connection', object: null, permissions: ['read'] },
                ],
            }),
        )
        expect(got.chosen).toBe(true)
        expect(got.sources).toEqual(['nginx', 'app'])
        expect(got.rawQuery).toBe(true)
        expect(untilFor(got.until)).toBe('2026-03-01T10:00:00Z')
    })

    it('sends the name with the grant, and none when it is blank', () => {
        expect(grantFor(draft({ name: '  My agent ' }), explore).name).toBe('My agent')
        expect(grantFor(draft({ name: '   ' }), explore).name).toBeUndefined()
    })
})

describe('grantFor', () => {
    const now = Date.UTC(2026, 0, 1)

    it('sends chosen sources only when the set is narrowed', () => {
        expect(grantFor(draft({ sources: ['nginx'] }), explore, now).sources).toEqual([])
        expect(grantFor(draft({ chosen: true, sources: ['nginx'] }), explore, now).sources).toEqual(['nginx'])
    })

    it('drops what the set cannot carry', () => {
        const fromExplore = grantFor(draft({ rawQuery: true }), explore, now)
        expect(fromExplore.raw_query).toBe(false)

        const fromManage = grantFor(
            draft({ set: 'manage', rawQuery: true, chosen: true, sources: ['nginx'], until: String(DAY) }),
            manage,
            now,
        )
        expect(fromManage).toEqual({
            set: 'manage',
            raw_query: true,
            sources: [],
            until: '2026-01-01T23:59:00.000Z',
        })
    })
})

describe('draftProblem', () => {
    it('wants a source when the set is narrowed to none', () => {
        expect(draftProblem(draft({ chosen: true }), explore)).not.toBe('')
        expect(draftProblem(draft({ chosen: true, sources: ['nginx'] }), explore)).toBe('')
        expect(draftProblem(draft(), explore)).toBe('')
    })

    it('wants an end for a set that needs one', () => {
        expect(draftProblem(draft({ set: 'manage' }), manage)).not.toBe('')
        expect(draftProblem(draft({ set: 'manage', until: String(DAY) }), manage)).toBe('')
    })
})

describe('groupPermissions', () => {
    it('groups by kind, keeping the order the server sent', () => {
        const groups = groupPermissions(manage.permissions)
        expect(groups.map((g) => g.title)).toEqual(['On sources', 'On connections', 'In general'])
        expect(groups[0].items.map((p) => p.name)).toEqual(['read', 'edit', 'raw_query'])
    })
})

describe('clientHost', () => {
    it('is the host of an https client id, and nothing for any other id', () => {
        expect(clientHost('https://client.example/oauth/metadata.json')).toBe('client.example')
        expect(clientHost('telescope-local')).toBe('')
        expect(clientHost('http://client.example/doc')).toBe('')
        expect(clientHost('https://')).toBe('')
    })
})

describe('describeReach', () => {
    const scope = (name: string | null) => ({ kind: 'source', object: name ? { name } : null })

    it('reads a manage connection as everything', () => {
        expect(describeReach({ set: 'manage', scopes: [scope(null)] })).toBe('All sources and connections')
    })

    it('names one chosen source and counts several', () => {
        expect(describeReach({ set: 'explore', scopes: [scope(null)] })).toBe('All sources')
        expect(describeReach({ set: 'explore', scopes: [scope('Nginx')] })).toBe('Nginx')
        expect(describeReach({ set: 'explore', scopes: [scope('Nginx'), scope('App')] })).toBe('2 sources')
    })

    it('says so when a chosen source is gone and nothing is left', () => {
        expect(describeReach({ set: 'explore', scopes: [] })).toBe('Nothing')
    })
})

describe('isFramed', () => {
    it('is false for a page that is its own top', () => {
        const win = { self: null as unknown, top: null as unknown }
        win.self = win
        win.top = win
        expect(isFramed(win)).toBe(false)
    })

    it('is true for a page inside another', () => {
        const top = {}
        const win = { self: null as unknown, top }
        win.self = win
        expect(isFramed(win)).toBe(true)
    })

    it('is true when the browser refuses the comparison', () => {
        const win = {
            get self(): unknown {
                return this
            },
            get top(): unknown {
                throw new Error('cross-origin')
            },
        }
        expect(isFramed(win)).toBe(true)
    })
})
