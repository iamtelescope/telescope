import { useMemo } from 'react'
import { Button, Flex, Skeleton } from '@gravity-ui/uikit'
import { Calendar, Gear, PlayFill } from '@gravity-ui/icons'

import { canViewAuditLog, historyLoader, type AuditObjectKind } from '@/api/audit'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { DataTableCard } from '@/components/common/DataTableCard'
import controls from '@/explorer/ExplorerControls.module.css'
import { AuditLog, auditSkeletonColumns } from './AuditLog'
import styles from './AuditLog.module.css'

/** The History tab of a connection, source, service account, group or person. */
export function HistoryPanel({ kind, name }: { kind: AuditObjectKind; name: string }) {
    const loader = useMemo(() => historyLoader(kind, name), [kind, name])
    const user = useCurrentUser()
    return <AuditLog loader={loader} qa="history" urlKey="h" showsClient={canViewAuditLog(user)} />
}

/** The tab before its object has loaded: the same bar, disabled, over the columns the reader has on. */
export function HistoryPanelSkeleton() {
    return (
        <Flex direction="column" gap="spacing-2">
            <Flex gap="spacing-2" alignItems="center">
                <Button view="action" disabled>
                    <Button.Icon>
                        <PlayFill width={12} height={12} />
                    </Button.Icon>
                    Execute
                </Button>
                <Button view="outlined" disabled>
                    <Button.Icon>
                        <Calendar />
                    </Button.Icon>
                    Last 7 days
                </Button>
                <div className={controls.spacer} />
                <Button view="outlined" disabled>
                    <Button.Icon>
                        <Gear />
                    </Button.Icon>
                    Columns
                </Button>
            </Flex>
            <Skeleton className={styles.editorSkeleton} />
            <DataTableCard
                loading
                columns={auditSkeletonColumns()}
                isEmpty
                emptyText=""
                pagination={{
                    page: 1,
                    pageSize: 50,
                    pageSizeOptions: [],
                    total: 0,
                    onPageChange: () => {},
                    onPageSizeChange: () => {},
                }}
            >
                {null}
            </DataTableCard>
        </Flex>
    )
}
