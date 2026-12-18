import type { ContextColumnsData } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { DockerContextColumns } from './DockerContextColumns'
import { ScopeFields } from './ScopeFields'
import { KubernetesContextColumns } from './KubernetesContextColumns'

interface ContextColumnsProps {
    source: Source
    /** Current selections, keyed by context column name. */
    value: Record<string, string>
    onChange: (name: string, value: string) => void
    data: ContextColumnsData | null
    /** The scope popup of a ClickHouse source, which the empty results can open too. */
    scopeOpen: boolean
    onScopeOpenChange: (open: boolean) => void
    onScopeApply: () => void
}

/**
 * Scope controls a source offers *before* the query runs. Docker and
 * Kubernetes have their own; a ClickHouse source has the fields its settings name.
 *
 * Selections travel as `ctx_*` in the URL and `context_columns` on the request.
 * Values are stored comma-separated because that is how they round-trip through
 * the query string.
 */
export function ContextColumns({
    source,
    value,
    onChange,
    data,
    scopeOpen,
    onScopeOpenChange,
    onScopeApply,
}: ContextColumnsProps) {
    if (source.kind === 'docker') {
        return <DockerContextColumns value={value} onChange={onChange} data={data} />
    }
    if (source.kind === 'kubernetes') {
        return <KubernetesContextColumns source={source} value={value} onChange={onChange} />
    }
    if (source.scope?.length) {
        return (
            <ScopeFields
                source={source}
                value={value}
                onChange={onChange}
                open={scopeOpen}
                onOpenChange={onScopeOpenChange}
                onApply={onScopeApply}
            />
        )
    }
    return null
}
