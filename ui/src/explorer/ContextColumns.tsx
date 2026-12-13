import type { ContextColumnsData } from '@/api/explorer'
import type { Source } from '@/api/sources'
import { DockerContextColumns } from './DockerContextColumns'
import { KubernetesContextColumns } from './KubernetesContextColumns'

interface ContextColumnsProps {
    source: Source
    /** Current selections, keyed by context column name. */
    value: Record<string, string>
    onChange: (name: string, value: string) => void
    data: ContextColumnsData | null
}

/**
 * Scope controls a source offers *before* the query runs. Only Docker and
 * Kubernetes have any; ClickHouse and StarRocks scope through the query itself.
 *
 * Selections travel as `ctx_*` in the URL and `context_columns` on the request.
 * Values are stored comma-separated because that is how they round-trip through
 * the query string.
 */
export function ContextColumns({ source, value, onChange, data }: ContextColumnsProps) {
    if (source.kind === 'docker') {
        return <DockerContextColumns value={value} onChange={onChange} data={data} />
    }
    if (source.kind === 'kubernetes') {
        return <KubernetesContextColumns source={source} value={value} onChange={onChange} />
    }
    return null
}
