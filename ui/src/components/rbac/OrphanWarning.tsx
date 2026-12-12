import { useState } from 'react'
import { Alert, Flex, Label, Loader } from '@gravity-ui/uikit'

import { listOrphanedServiceAccounts, type OrphanedAccounts, type OwnershipChange } from '@/api/serviceAccounts'
import { useAbortableEffect } from '@/app/useAbortableEffect'

interface OrphanWarningProps {
    /** Asked only while the dialog is open, so it is fresh when it is read. */
    open: boolean
    change: OwnershipChange
    /** The action, finishing "If you …": "deactivate this user", "delete this group". */
    action: string
}

/**
 * Inside the confirm dialog of an action that can leave service accounts with
 * no active person behind them. Says which, so the reader can hand them over
 * first; says nothing when none would be affected. Never stops the action.
 */
export function OrphanWarning({ open, change, action }: OrphanWarningProps) {
    const [orphans, setOrphans] = useState<OrphanedAccounts | null>(null)
    const key = JSON.stringify(change)

    useAbortableEffect(
        (signal) => {
            if (!open) {
                return
            }
            setOrphans(null)
            void listOrphanedServiceAccounts(change, signal).then((r) => {
                if (!r.aborted) {
                    setOrphans(r.result && r.data ? r.data : { service_accounts: [], hidden: 0 })
                }
            })
        },
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [open, key],
    )

    if (orphans === null) {
        return open ? <Loader size="s" /> : null
    }
    const names = orphans.service_accounts
    const count = names.length + orphans.hidden
    if (count === 0) {
        return null
    }
    return (
        <Alert
            theme="warning"
            qa="orphan-warning"
            title={
                count === 1
                    ? '1 service account would be left without an active owner'
                    : `${count} service accounts would be left without an active owner`
            }
            message={
                <Flex direction="column" gap="spacing-2">
                    <span>
                        If you {action}, no active person stands behind these accounts any more. Their tokens keep
                        working; make someone else an owner first.
                    </span>
                    <Flex gap="spacing-1" wrap>
                        {names.map((name) => (
                            <Label key={name} theme="warning">
                                {name}
                            </Label>
                        ))}
                        {orphans.hidden > 0 && (
                            <Label theme="warning">
                                {names.length > 0 ? `and ${orphans.hidden} more` : orphans.hidden} you cannot see
                            </Label>
                        )}
                    </Flex>
                </Flex>
            }
        />
    )
}
