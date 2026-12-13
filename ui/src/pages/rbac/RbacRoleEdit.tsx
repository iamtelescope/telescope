import { useCallback, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Flex, Loader, Text } from '@gravity-ui/uikit'
import { Key } from '@gravity-ui/icons'

import { getRole, roleHref, updateRole, type Role } from '@/api/roles'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { Page } from '@/components/layout/Page'
import { RoleForm } from './RoleForm'

export function RbacRoleEdit() {
    const navigate = useNavigate()
    const { roleKind: kind = '', roleSlug: slug = '' } = useParams()
    const [role, setRole] = useState<Role | null>(null)
    const [loading, setLoading] = useState(true)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            const response = await getRole(kind, slug, signal)
            if (response.aborted) {
                return
            }
            setLoading(false)
            setRole(response.result && response.data ? response.data : null)
        },
        [kind, slug],
    )
    useAbortableEffect((signal) => void load(signal), [load])

    const back = () => navigate(roleHref(kind, slug))

    return (
        <Page
            crumbs={[
                { text: 'Roles', href: '/rbac/roles', icon: Key },
                ...(role ? [{ text: role.name, href: roleHref(kind, slug) }] : []),
                { text: 'Edit' },
            ]}
        >
            {loading ? (
                <Flex justifyContent="center" style={{ padding: 'var(--g-spacing-8)' }}>
                    <Loader size="m" />
                </Flex>
            ) : !role ? (
                <Text variant="body-2">Role not found.</Text>
            ) : role.builtin ? (
                <Text variant="body-2">A built-in role cannot be changed. Duplicate it to make your own.</Text>
            ) : (
                <RoleForm
                    editing={{ slug: role.slug, bindingCount: role.binding_count }}
                    initial={{
                        kind: role.type,
                        name: role.name,
                        description: role.description,
                        permissions: role.permissions,
                    }}
                    submitText="Save"
                    onSubmit={(input) =>
                        updateRole(kind, slug, {
                            name: input.name,
                            description: input.description,
                            permissions: input.permissions,
                        })
                    }
                    onSuccess={back}
                    onCancel={back}
                />
            )}
        </Page>
    )
}
