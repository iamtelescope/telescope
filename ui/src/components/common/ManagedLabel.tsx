import { Button, Flex, Label } from '@gravity-ui/uikit'
import { LinkSlash } from '@gravity-ui/icons'

import type { DataTableColumn } from '@/components/table/DataTable'
import styles from './ManagedAlert.module.css'
import columnStyles from './tableColumns.module.css'
import { UnmanageControl, type Unmanage } from './Unmanage'

/** ManagedAlert for one row of a list: the row is an object of its own, with its own label. */
export function ManagedLabel({ manager, short }: { manager?: string; short?: boolean }) {
    if (!manager) {
        return null
    }
    return (
        <Label theme="info" size="xs" title={`Managed by ${manager}`} qa="managed-label" className={styles.label}>
            {short ? manager : `managed by ${manager}`}
        </Label>
    )
}

/** The heading of `managedColumn`, for a skeleton that lists its columns by hand. */
export const MANAGED_COLUMN = {
    id: 'manager',
    name: 'Managed by',
    width: 110,
    className: columnStyles.shrink,
    meta: { shrink: true },
}

/**
 * The tool that manages each row, in a column of its own. Always there, also
 * when no row on the page has one, so the table keeps its shape between pages.
 *
 * `unmanage` is for rows with no page of their own, the role bindings: where
 * the label is, a button removes it.
 */
export function managedColumn<T>(
    get: (item: T) => string | undefined,
    unmanage?: { what: string; of: (item: T) => Unmanage | undefined },
): DataTableColumn<T> {
    return {
        ...MANAGED_COLUMN,
        template: (item) => {
            const manager = get(item)
            if (!manager) {
                return '—'
            }
            const label = <ManagedLabel manager={manager} short />
            const how = unmanage?.of(item)
            if (!unmanage || !how) {
                return label
            }
            return (
                <Flex gap="spacing-1" alignItems="center">
                    {label}
                    <UnmanageControl
                        manager={manager}
                        what={unmanage.what}
                        unmanage={how}
                        trigger={(ask) => (
                            <Button
                                view="flat"
                                size="xs"
                                title={`Remove from ${manager} management`}
                                aria-label={`Remove from ${manager} management`}
                                onClick={ask}
                                qa="managed-remove-row"
                            >
                                <Button.Icon>
                                    <LinkSlash />
                                </Button.Icon>
                            </Button>
                        )}
                    />
                </Flex>
            )
        },
    }
}
