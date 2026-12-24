import { useState, type ReactNode } from 'react'
import { Flex, Label } from '@gravity-ui/uikit'

/** How many permissions are shown before the rest folds: about one line of a table column. */
const SHOWN = 3

interface PermissionLabelsProps {
    permissions: string[]
    /** What stands for an empty list. */
    empty?: ReactNode
}

/** Permissions as labels: the first few, and one more label that opens the rest. */
export function PermissionLabels({ permissions, empty = '—' }: PermissionLabelsProps) {
    const [open, setOpen] = useState(false)
    if (permissions.length === 0) {
        return <>{empty}</>
    }
    const shown = open ? permissions : permissions.slice(0, SHOWN)
    const hidden = permissions.length - shown.length
    return (
        <Flex gap="spacing-1" wrap>
            {shown.map((permission) => (
                <Label key={permission} theme="normal">
                    {permission}
                </Label>
            ))}
            {hidden > 0 && (
                <Label theme="info" onClick={() => setOpen(true)} qa="permissions-more">
                    {`show ${hidden} more`}
                </Label>
            )}
        </Flex>
    )
}
