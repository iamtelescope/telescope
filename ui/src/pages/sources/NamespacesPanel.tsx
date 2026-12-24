import { useState } from 'react'
import { Card, Flex, Icon, Text, TextInput } from '@gravity-ui/uikit'
import { Magnifier } from '@gravity-ui/icons'

import type { ContextNamespaces } from '@/api/sources'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { searchNamespaces } from './namespaceRows'
import type { NamespacePreviewState } from './useNamespacePreview'
import styles from './NamespacesPanel.module.css'

const COLUMNS: DataTableColumn<ContextNamespaces>[] = [
    { id: 'context', name: 'Context', width: 180, meta: { sort: true } },
    {
        id: 'count',
        name: 'Count',
        width: 90,
        meta: { sort: (a, b) => a.namespaces.length - b.namespaces.length },
        template: (row) => (row.error ? '—' : row.namespaces.length),
    },
    {
        id: 'namespaces',
        name: 'Namespaces',
        template: (row) => (
            <div className={styles.names}>
                {row.error ? (
                    <Text variant="body-1" color="danger-heavy">
                        {row.error}
                    </Text>
                ) : (
                    row.namespaces.join(', ') || (
                        <Text variant="body-1" color="hint">
                            none
                        </Text>
                    )
                )}
            </div>
        ),
    },
]

/** What the namespace settings keep in each cluster, beside the form that edits them. */
export function NamespacesPanel({ source }: { source: NamespacePreviewState }) {
    const [search, setSearch] = useState('')
    const contexts = source.preview?.contexts ?? []
    const total = contexts.reduce((sum, row) => sum + row.namespaces.length, 0)
    const failed = contexts.filter((row) => row.error).length

    return (
        <Card view="outlined" className={styles.card} qa="namespaces-panel">
            <Flex direction="column" gap="spacing-3">
                <Text variant="subheader-2" as="h2" qa="namespaces-count">
                    Namespaces: {total} in {contexts.length - failed} of {contexts.length}{' '}
                    {contexts.length === 1 ? 'context' : 'contexts'}
                </Text>
                {!source.current && (
                    <Text variant="body-1" color="warning-heavy" qa="namespaces-old">
                        The settings changed after this answer. Press Show namespaces again.
                    </Text>
                )}
                {failed > 0 && (
                    <Text variant="body-1" color="secondary" qa="namespaces-partial">
                        {failed} {failed === 1 ? 'context' : 'contexts'} gave no answer, so the list is not full.
                    </Text>
                )}
                <TextInput
                    placeholder="Search namespaces"
                    startContent={<Icon data={Magnifier} size={16} className={styles.searchIcon} />}
                    value={search}
                    onUpdate={setSearch}
                    hasClear
                    qa="namespaces-search"
                />
                <DataTable
                    data={searchNamespaces(contexts, search)}
                    columns={COLUMNS}
                    getRowId={(row) => row.context}
                    defaultSortState={[{ column: 'context', order: 'asc' }]}
                    scrollClassName={styles.scroll}
                    stickyHeader
                    emptyMessage="No namespace matches the search."
                    qa="namespaces-table"
                />
            </Flex>
        </Card>
    )
}
