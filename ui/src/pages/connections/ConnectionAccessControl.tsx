import { useCallback } from 'react'

import {
    canGrant,
    grantConnectionRole,
    listRoleBindings,
    revokeConnectionRole,
    type Connection,
} from '@/api/connections'
import { unmanageRoleBinding } from '@/api/unmanage'
import { AccessControl, type RoleBindingListParams, type Subject } from '@/components/rbac/AccessControl'

export function ConnectionAccessControl({ connection }: { connection: Connection }) {
    const list = useCallback(
        (params: RoleBindingListParams, signal?: AbortSignal) => listRoleBindings(connection.slug, params, signal),
        [connection.slug],
    )
    const grant = useCallback(
        (subject: Subject, role: string) => grantConnectionRole(connection.slug, subject, role),
        [connection.slug],
    )
    const revoke = useCallback(
        (subject: Subject, role: string) => revokeConnectionRole(connection.slug, subject, role),
        [connection.slug],
    )
    const unmanage = useCallback(
        (subject: Subject, role: string) => unmanageRoleBinding('connections', connection.slug, subject, role),
        [connection.slug],
    )

    return (
        <AccessControl
            editable={canGrant(connection)}
            roleKind="connection"
            object={connection.slug}
            list={list}
            grant={grant}
            revoke={revoke}
            unmanage={unmanage}
        />
    )
}
