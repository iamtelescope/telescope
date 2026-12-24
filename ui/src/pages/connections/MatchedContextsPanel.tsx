import { Card, Flex, Text } from '@gravity-ui/uikit'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { MatchedContext } from '@/api/connections'
import type { MatchedContexts } from './useConnectionTest'
import styles from './MatchedContextsPanel.module.css'

// meta.sort makes each column sortable; the HOC does the comparison.
const CONTEXT_COLUMNS: DataTableColumn<MatchedContext>[] = [
    { id: 'name', name: 'Name', meta: { sort: true } },
    { id: 'cluster', name: 'Cluster', meta: { sort: true } },
    { id: 'user', name: 'User', meta: { sort: true } },
    { id: 'namespace', name: 'Namespace', meta: { sort: true } },
]

interface MatchedContextsPanelProps {
    contexts: MatchedContexts
}

/**
 * Which kubeconfig contexts survived the filter. Lives beside the form on wide
 * screens so the filter expression and its effect are visible at once.
 */
export function MatchedContextsPanel({ contexts }: MatchedContextsPanelProps) {
    return (
        <Card view="outlined" className={styles.card}>
            <Flex direction="column" gap="spacing-3">
                <Text variant="subheader-2" as="h2">
                    Matched contexts ({contexts.matched.length} of {contexts.total})
                </Text>
                {contexts.matched.length === 0 ? (
                    <Text variant="body-1" color="secondary">
                        The context filter excluded every context in this kubeconfig.
                    </Text>
                ) : (
                    <DataTable
                        data={contexts.matched}
                        columns={CONTEXT_COLUMNS}
                        getRowId={(row) => row.name}
                        defaultSortState={[{ column: 'name', order: 'asc' }]}
                        // Fill the aside; the panel exists to give this room.
                        className={styles.table}
                        scrollClassName={styles.scroll}
                        stickyHeader
                    />
                )}
            </Flex>
        </Card>
    )
}
