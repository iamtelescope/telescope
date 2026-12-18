import { useMemo, useState } from 'react'
import { Button, Flex, Icon } from '@gravity-ui/uikit'
import { Hierarchy } from '@gravity-ui/icons'

import type { Source } from '@/api/sources'
import { DEFAULT_MAX_STREAMS } from '@/pages/sources/sourceDraft'
import { ScopePanel } from './ScopePanel'
import { formatStreams } from './streamsMatch'
import { StreamsMatchLabel } from './StreamsMatchLabel'
import { useStreamsSummary } from './useStreamsSummary'

/** Context columns travel as comma-joined strings; the wire wants lists. */
function toList(value: string | undefined): string[] {
    return (value ?? '').split(',').filter(Boolean)
}

interface KubernetesContextColumnsProps {
    source: Source
    value: Record<string, string>
    onChange: (name: string, value: string) => void
}

/**
 * Scope control for a Kubernetes source: which log streams to read. This
 * narrows the query BEFORE it runs, which is why it sits above the query editor
 * rather than inside it.
 *
 * One control, because the whole of the answer is built in one place. Both
 * halves of it — the branch of the fleet you pick by browsing, and the
 * expression that matches on labels, status or node — live in the scope panel,
 * beside the list of streams they resolve to.
 *
 * The count beside it reports what the APPLIED selection resolves to, so the
 * fan-out is visible before the query runs rather than after.
 *
 * The button toggles. That works only because the panel's own outside-click
 * handler skips this button: otherwise the mousedown would close the panel and
 * the click that followed would open it straight back up.
 */
export function KubernetesContextColumns({ source, value, onChange }: KubernetesContextColumnsProps) {
    const [scopeOpen, setScopeOpen] = useState(false)

    const containersFilter = value.containers_flyql_filter ?? ''
    const params = useMemo(
        () => ({ scope: toList(value.scope), containers_flyql_filter: containersFilter }),
        [value.scope, containersFilter],
    )

    const summary = useStreamsSummary(source.slug, params, true)

    // The server refuses a query above this, so the toolbar and the panel warn
    // about it here rather than letting Execute be the one to say so.
    const maxStreams = Number(source.data?.max_streams ?? DEFAULT_MAX_STREAMS)

    return (
        <Flex gap="spacing-2" alignItems="center" wrap>
            {/* Streams rather than pods: one container is one apiserver
                request, so this number is what a run actually costs. */}
            <Button
                view="outlined"
                loading={summary.loading}
                selected={scopeOpen}
                onClick={() => setScopeOpen((open) => !open)}
                qa="open-scope"
            >
                <Button.Icon>
                    <Icon data={Hierarchy} size={16} />
                </Button.Icon>
                Scope: {formatStreams(summary.result)}
            </Button>

            <StreamsMatchLabel result={summary.result} error={summary.error} limit={maxStreams} />

            <ScopePanel
                open={scopeOpen}
                onClose={() => setScopeOpen(false)}
                slug={source.slug}
                kind={source.kind}
                limit={maxStreams}
                value={value.scope ?? ''}
                onChange={(next) => onChange('scope', next)}
                filter={containersFilter}
                onFilterChange={(next) => onChange('containers_flyql_filter', next)}
            />
        </Flex>
    )
}
