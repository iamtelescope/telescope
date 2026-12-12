import type { MetadataStatus } from '@/api/explorer'

/**
 * How long ago the collector last reported, rounded down to the coarsest unit
 * that is still true.
 *
 * The exact number is never what the reader needs -- "four minutes ago" and "a
 * while ago" lead to the same action -- and a ticking seconds counter would read
 * as precision this does not have.
 */
export function sinceText(iso?: string): string {
    if (!iso) {
        return 'a while ago'
    }
    const seconds = Math.round((Date.now() - new Date(iso).getTime()) / 1000)
    if (!Number.isFinite(seconds) || seconds < 0) {
        return 'a while ago'
    }
    if (seconds < 120) {
        return 'less than two minutes ago'
    }
    const minutes = Math.floor(seconds / 60)
    if (minutes < 60) {
        return `${minutes} minutes ago`
    }
    const hours = Math.floor(minutes / 60)
    if (hours < 24) {
        return hours === 1 ? 'an hour ago' : `${hours} hours ago`
    }
    const days = Math.floor(hours / 24)
    return days === 1 ? 'a day ago' : `${days} days ago`
}

/** True when nothing is filling this source's metadata right now. */
export function collectorStopped(status: MetadataStatus): boolean {
    return status.collector !== 'running'
}
