import type { RateLimit, SystemLimits, SystemOverride, SystemOverrideBody } from '@/api/guardrails'
import type { RateDraft } from './limitsForm'
import { NO_LIMIT, rateText } from './limitsMath'
import type { OverrideMode } from './overrideForm'

export type SystemKey = 'api_rate_per_user' | 'mcp_rate_per_user'

export const SYSTEM_KEYS: SystemKey[] = ['api_rate_per_user', 'mcp_rate_per_user']

/** The server fields whose errors the forms of the system guardrails show on a control. */
export const SYSTEM_FIELDS = SYSTEM_KEYS.flatMap((key) => [key, `${key}.requests`, `${key}.period`])

export const SYSTEM_LABELS: Record<SystemKey, string> = {
    api_rate_per_user: 'API and web interface',
    mcp_rate_per_user: 'MCP',
}

/** The system guardrails as the form holds them: a rate that is off keeps what was typed. */
export interface SystemDraft {
    api: RateDraft
    mcp: RateDraft
}

/**
 * Where a limit that is switched on starts. The API one is generous on
 * purpose: one page of this interface makes many requests, and a low limit
 * locks out the page it is changed on.
 */
const DEFAULT_RATE: Record<SystemKey, { requests: number; periodMs: number }> = {
    api_rate_per_user: { requests: 6000, periodMs: 60_000 },
    mcp_rate_per_user: { requests: 600, periodMs: 60_000 },
}

function rateDraft(rate: RateLimit | null, key: SystemKey): RateDraft {
    return rate ? { on: true, requests: rate.requests, periodMs: rate.period_ms } : { on: false, ...DEFAULT_RATE[key] }
}

export function draftFromSystem(l: SystemLimits): SystemDraft {
    return {
        api: rateDraft(l.api_rate_per_user, 'api_rate_per_user'),
        mcp: rateDraft(l.mcp_rate_per_user, 'mcp_rate_per_user'),
    }
}

/** An emptied number is sent as 0, so the server answers with an error on that field. */
export function systemFromDraft(d: SystemDraft): SystemLimits {
    const rateOf = (r: RateDraft) => (r.on ? { requests: r.requests ?? 0, period_ms: r.periodMs } : null)
    return { api_rate_per_user: rateOf(d.api), mcp_rate_per_user: rateOf(d.mcp) }
}

export interface SystemRateOverrideDraft {
    mode: OverrideMode
    requests: number | null
    periodMs: number
}

export interface SystemOverrideDraft {
    subject: string
    api: SystemRateOverrideDraft
    mcp: SystemRateOverrideDraft
}

/** A value the server refuses: an emptied number in "own" must not turn into "no limit". */
const INVALID = -1

function overrideRateDraft(own: RateLimit | null, base: RateLimit | null, key: SystemKey): SystemRateOverrideDraft {
    const start = base ?? { requests: DEFAULT_RATE[key].requests, period_ms: DEFAULT_RATE[key].periodMs }
    if (own === null) {
        return { mode: 'inherit', requests: start.requests, periodMs: start.period_ms }
    }
    if (own.requests === 0) {
        return { mode: 'none', requests: start.requests, periodMs: start.period_ms }
    }
    return { mode: 'own', requests: own.requests, periodMs: own.period_ms }
}

/** "Own" values the override does not set start from the limit for everyone. */
export function draftFromSystemOverride(o: SystemOverride | null, base: SystemLimits): SystemOverrideDraft {
    return {
        subject: o?.subject.name ?? '',
        api: overrideRateDraft(o?.api_rate_per_user ?? null, base.api_rate_per_user, 'api_rate_per_user'),
        mcp: overrideRateDraft(o?.mcp_rate_per_user ?? null, base.mcp_rate_per_user, 'mcp_rate_per_user'),
    }
}

function overrideRate(d: SystemRateOverrideDraft): RateLimit | null {
    if (d.mode === 'inherit') {
        return null
    }
    if (d.mode === 'none') {
        return { requests: 0, period_ms: 0 }
    }
    return { requests: d.requests ?? INVALID, period_ms: d.periodMs }
}

export function bodyFromSystemDraft(d: SystemOverrideDraft): SystemOverrideBody {
    return {
        subject: d.subject,
        api_rate_per_user: overrideRate(d.api),
        mcp_rate_per_user: overrideRate(d.mcp),
    }
}

/** What the override says about one limit; null when it leaves it as for everyone. */
export function systemOverrideText(o: SystemOverride, key: SystemKey): string | null {
    const rate = o[key]
    if (rate === null) {
        return null
    }
    return rate.requests === 0 ? NO_LIMIT : rateText(rate)
}
