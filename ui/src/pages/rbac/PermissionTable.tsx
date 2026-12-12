import { Flex, Label, Text } from '@gravity-ui/uikit'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { PermissionChoice } from '@/api/roles'
import styles from '@/components/common/tableColumns.module.css'

export interface PermissionRow {
    name: string
    description: string
    operations: string[]
    /** A permission the role carries that this server's catalogue does not know. */
    unknown: boolean
}

/** The rows for `permissions`, described from the catalogue of their kind; unknown ones flagged. */
export function permissionRows(permissions: string[], catalog: PermissionChoice[]): PermissionRow[] {
    return permissions.map((name) => {
        const known = catalog.find((c) => c.name === name)
        return known
            ? { name, description: known.description, operations: known.operations, unknown: false }
            : { name, description: '', operations: [], unknown: true }
    })
}

const columns: DataTableColumn<PermissionRow>[] = [
    {
        id: 'name',
        name: 'Permission',
        width: 240,
        className: styles.shrink,
        meta: { shrink: true },
        template: (row) => (
            <Flex direction="column" gap="spacing-1" alignItems="flex-start">
                <Text variant="code-1">{row.name}</Text>
                {row.unknown && <Label theme="warning">Unknown to this server</Label>}
            </Flex>
        ),
    },
    {
        id: 'operations',
        name: 'What it allows',
        template: (row) =>
            row.unknown ? (
                <Text color="secondary">Gives nothing on this server version.</Text>
            ) : (
                <Flex direction="column" gap="spacing-1">
                    <Text>{row.description}</Text>
                    <ul style={{ margin: 0, paddingInlineStart: 'var(--g-spacing-5)' }}>
                        {row.operations.map((op) => (
                            <li key={op}>
                                <Text color="secondary">{op}</Text>
                            </li>
                        ))}
                    </ul>
                </Flex>
            ),
    },
]

/** What a set of permissions allows, one row per permission. */
export function PermissionTable({ rows, qa }: { rows: PermissionRow[]; qa?: string }) {
    return (
        <DataTable qa={qa} data={rows} columns={columns} getRowId={(row) => row.name} emptyMessage="No permissions" />
    )
}
