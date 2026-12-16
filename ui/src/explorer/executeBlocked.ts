import type { Quota } from '@/api/guardrails'
import type { Source } from '@/api/sources'
import { formatDuration, windowMs } from '@/guardrails/limitsMath'
import { listScopeLabels, missingScopeFields } from './scopeSelection'
import type { ExplorerState } from './useExplorerState'

/**
 * A window the limits would refuse is stopped here rather than sent: the
 * server checks it too, but saying so next to the picker is the point.
 */
export function rangeRefusal(state: Pick<ExplorerState, 'from' | 'to'>, quota: Quota | null): string {
    const span = windowMs(state.from, state.to, Date.now())
    const from = quota?.max_time_range_from
    if (quota?.max_time_range_ms == null || !from || span === null || span <= quota.max_time_range_ms) {
        return ''
    }
    return `The time range is longer than the ${formatDuration(quota.max_time_range_ms)} allowed on ${from.kind}${from.name ? ` ${from.name}` : ''}.`
}

/** Why the query cannot be run as it stands, or an empty string: every Execute button asks here. */
export function executeBlocked(
    source: Source,
    state: Pick<ExplorerState, 'from' | 'to' | 'contextColumns'>,
    quota: Quota | null,
): string {
    const missing = missingScopeFields(source, state.contextColumns)
    return (
        rangeRefusal(state, quota) ||
        (missing.length > 0 ? `This source needs a scope: choose ${listScopeLabels(source, missing)} first.` : '')
    )
}
