import { describe, expect, it } from 'vitest'

import type { SystemLimits, SystemOverride } from '@/api/guardrails'
import {
    bodyFromSystemDraft,
    draftFromSystem,
    draftFromSystemOverride,
    systemFromDraft,
    systemOverrideText,
} from './systemForm'

const unset: SystemLimits = { api_rate_per_user: null, mcp_rate_per_user: null }
const set: SystemLimits = {
    api_rate_per_user: { requests: 600, period_ms: 60_000 },
    mcp_rate_per_user: { requests: 30, period_ms: 3_600_000 },
}

const override = (patch: Partial<SystemOverride>): SystemOverride => ({
    subject: { kind: 'user', name: 'alice' },
    api_rate_per_user: null,
    mcp_rate_per_user: null,
    create_time: '',
    update_time: '',
    ...patch,
})

describe('system guardrails form', () => {
    it('round-trips what the server sends', () => {
        expect(systemFromDraft(draftFromSystem(set))).toEqual(set)
        expect(systemFromDraft(draftFromSystem(unset))).toEqual(unset)
    })

    it('keeps a value while the limit is off, and sends null for it', () => {
        const draft = draftFromSystem(unset)
        expect(draft.api.on).toBe(false)
        expect(draft.api.requests).toBeGreaterThan(0)
        draft.mcp.on = true
        expect(systemFromDraft(draft).mcp_rate_per_user).toEqual({ requests: 600, period_ms: 60_000 })
        expect(systemFromDraft(draft).api_rate_per_user).toBeNull()
    })

    it('sends an emptied number as 0 for the server to reject', () => {
        const draft = draftFromSystem(set)
        draft.api.requests = null
        expect(systemFromDraft(draft).api_rate_per_user).toEqual({ requests: 0, period_ms: 60_000 })
    })
})

describe('system override form', () => {
    it('starts a new override as for everyone, with the values for everyone ready for "own"', () => {
        const d = draftFromSystemOverride(null, set)
        expect(d.api).toEqual({ mode: 'inherit', requests: 600, periodMs: 60_000 })
        expect(d.mcp).toEqual({ mode: 'inherit', requests: 30, periodMs: 3_600_000 })
        expect(bodyFromSystemDraft({ ...d, subject: 'alice' })).toEqual({
            subject: 'alice',
            api_rate_per_user: null,
            mcp_rate_per_user: null,
        })
    })

    it('reads the three states back', () => {
        const d = draftFromSystemOverride(
            override({
                api_rate_per_user: { requests: 0, period_ms: 0 },
                mcp_rate_per_user: { requests: 5, period_ms: 60_000 },
            }),
            set,
        )
        expect(d.api.mode).toBe('none')
        expect(d.mcp).toEqual({ mode: 'own', requests: 5, periodMs: 60_000 })
        const body = bodyFromSystemDraft(d)
        expect(body.api_rate_per_user).toEqual({ requests: 0, period_ms: 0 })
        expect(body.mcp_rate_per_user).toEqual({ requests: 5, period_ms: 60_000 })
    })

    it('never turns an emptied "own" number into no limit', () => {
        const d = draftFromSystemOverride(null, unset)
        d.api = { ...d.api, mode: 'own', requests: null }
        expect(bodyFromSystemDraft(d).api_rate_per_user?.requests).toBe(-1)
    })

    it('says what the override sets and nothing about the rest', () => {
        const o = override({ api_rate_per_user: { requests: 0, period_ms: 0 } })
        expect(systemOverrideText(o, 'api_rate_per_user')).toBe('No limit')
        expect(systemOverrideText(o, 'mcp_rate_per_user')).toBeNull()
        expect(
            systemOverrideText(
                override({ mcp_rate_per_user: { requests: 5, period_ms: 60_000 } }),
                'mcp_rate_per_user',
            ),
        ).toBe('5 per 1 m')
    })
})
