import { useState } from 'react'
import { ActionTooltip, Button, Card, Flex, Icon, Label, Spin, Text, TextInput, type IconData } from '@gravity-ui/uikit'
import { Funnel, FunnelXmark, Magnifier } from '@gravity-ui/icons'

import type { ListedContext } from '@/api/connections'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'
import { searchContexts, type ContextPick } from './contextFilter'
import type { ContextTest, KubeContexts } from './useKubeContexts'
import styles from './ContextsPanel.module.css'

function TestResult({ test }: { test: ContextTest | undefined }) {
    if (!test) {
        return (
            <Text variant="body-1" color="hint">
                not tested
            </Text>
        )
    }
    if (test.state === 'running') {
        return <Spin size="xs" />
    }
    if (test.state === 'ok') {
        return <Label theme="success">Connected</Label>
    }
    return (
        <Text variant="body-1" color="danger-heavy">
            {test.message}
        </Text>
    )
}

interface RowActionProps {
    icon: IconData
    title: string
    label: string
    qa: string
    onClick: () => void
}

function RowAction({ icon, title, label, qa, onClick }: RowActionProps) {
    return (
        <ActionTooltip title={title} description="Click again to undo">
            <Button view="flat" size="s" qa={qa} aria-label={label} onClick={onClick}>
                <Icon data={icon} size={14} />
            </Button>
        </ActionTooltip>
    )
}

interface ContextsPanelProps {
    source: KubeContexts
    onToggle: (pick: ContextPick, name: string) => void
}

/**
 * Every context of the kubeconfig, with the ones the filter leaves out dimmed.
 * Beside the form on a wide screen, so the filter and its effect are visible at
 * once. Nothing here asks a cluster until a test is pressed.
 */
export function ContextsPanel({ source, onToggle }: ContextsPanelProps) {
    const [search, setSearch] = useState('')
    const [confirming, setConfirming] = useState(false)
    const { contexts, matched, tests, run } = source
    const all = contexts ?? []
    const shown = searchContexts(all, search)
    const dim = (row: ListedContext) => (row.matched ? undefined : styles.leftOut)
    const clusters = `${matched.length} ${matched.length === 1 ? 'cluster' : 'clusters'}`

    const columns: DataTableColumn<ListedContext>[] = [
        {
            id: 'actions',
            width: 130,
            template: (row) => (
                <Flex alignItems="center" gap="spacing-1">
                    <Button
                        view="outlined"
                        size="s"
                        qa="context-test"
                        aria-label={`Test ${row.name}`}
                        disabled={tests[row.name]?.state === 'running'}
                        onClick={() => source.test(row.name)}
                    >
                        Test
                    </Button>
                    <RowAction
                        icon={Funnel}
                        title="Include"
                        label={`Include ${row.name}`}
                        qa="context-include"
                        onClick={() => onToggle('included', row.name)}
                    />
                    <RowAction
                        icon={FunnelXmark}
                        title="Exclude"
                        label={`Exclude ${row.name}`}
                        qa="context-exclude"
                        onClick={() => onToggle('excluded', row.name)}
                    />
                </Flex>
            ),
        },
        {
            id: 'name',
            name: 'Name',
            width: 180,
            meta: { sort: true },
            template: (row) => (
                <span
                    className={styles.name}
                    title={row.matched ? row.name : `${row.name} (left out by the filter)`}
                    data-qa="context-name"
                    data-matched={row.matched}
                >
                    {row.name}
                </span>
            ),
        },
        {
            id: 'result',
            name: 'Result',
            width: 196,
            template: (row) => (
                <div className={styles.result}>
                    <TestResult test={tests[row.name]} />
                </div>
            ),
        },
        { id: 'cluster', name: 'Cluster', width: 170, meta: { sort: true } },
        { id: 'user', name: 'User', width: 130, meta: { sort: true } },
        { id: 'namespace', name: 'Namespace', width: 130, meta: { sort: true } },
    ]

    return (
        <Card view="outlined" className={styles.card} qa="contexts-panel">
            <Flex direction="column" gap="spacing-3">
                <Flex justifyContent="space-between" alignItems="center" gap="spacing-3" wrap>
                    <Text variant="subheader-2" as="h2" qa="contexts-count">
                        Matched contexts: {matched.length} of {all.length}
                    </Text>
                    {run ? (
                        <Flex alignItems="center" gap="spacing-3">
                            <Text variant="body-1" color="secondary" qa="contexts-progress">
                                {run.done} of {run.total} tested
                            </Text>
                            <Button view="outlined" size="s" qa="contexts-cancel" onClick={source.cancel}>
                                Cancel
                            </Button>
                        </Flex>
                    ) : (
                        <Button
                            view="outlined"
                            size="s"
                            qa="contexts-test-all"
                            disabled={matched.length === 0 || !source.current}
                            onClick={() => setConfirming(true)}
                        >
                            Test all matched
                        </Button>
                    )}
                </Flex>
                {source.note && (
                    <Text variant="body-1" color="secondary">
                        {source.note}
                    </Text>
                )}
                {source.invalid && (
                    <Text variant="body-1" color="warning-heavy" qa="contexts-filter-invalid">
                        The filter is not complete. The table shows the last one that was.
                    </Text>
                )}
                <TextInput
                    placeholder="Search contexts"
                    startContent={<Icon data={Magnifier} size={16} className={styles.searchIcon} />}
                    value={search}
                    onUpdate={setSearch}
                    hasClear
                    qa="contexts-search"
                />
                <DataTable
                    data={shown}
                    columns={columns}
                    getRowId={(row) => row.name}
                    defaultSortState={[{ column: 'name', order: 'asc' }]}
                    className={styles.table}
                    scrollClassName={styles.scroll}
                    rowClassName={dim}
                    stickyHeader
                    emptyMessage={
                        all.length === 0 ? 'The kubeconfig has no contexts.' : 'No context matches the search.'
                    }
                    qa="contexts-table"
                />
            </Flex>
            <ConfirmDialog
                open={confirming}
                caption={`Test ${clusters}?`}
                confirmText={`Test ${clusters}`}
                danger={false}
                onClose={() => setConfirming(false)}
                onConfirm={() => {
                    setConfirming(false)
                    void source.testAll()
                }}
            >
                The Telescope server sends one request to {clusters}, with the credentials of the kubeconfig. A cluster
                that does not answer takes up to 30 seconds.
            </ConfirmDialog>
        </Card>
    )
}
