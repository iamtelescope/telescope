import { useCallback, useState } from 'react'
import { useNavigate, useParams } from 'react-router-dom'
import { Button, DefinitionList, Flex, Icon, Label, Tab, TabList, TabProvider, Text } from '@gravity-ui/uikit'
import { Copy, Key, ListCheck, Pencil, TrashBin } from '@gravity-ui/icons'

import { Timestamp } from '@/components/common/Timestamp'
import { bindingCountText } from '@/api/roleForm'
import { deleteRole, getRole, getRolePermissions, roleHref, type PermissionChoice, type Role } from '@/api/roles'
import { canCreateRole, canDeleteRole, canEditRole } from '@/api/types'
import { useCurrentUser } from '@/app/BootstrapProvider'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { EmptyState } from '@/components/common/EmptyState'
import { Page } from '@/components/layout/Page'
import { RoleKindLabel } from '@/components/rbac/RoleKindLabel'
import { Section, SectionSkeleton } from '@/components/layout/Section'
import { PermissionTable, permissionColumns, permissionRows } from './PermissionTable'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { unmanageRole } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'

const DASH = '—'

function RoleTabs() {
    return (
        <TabProvider value="permissions">
            <TabList>
                <Tab value="permissions" icon={<Icon data={ListCheck} size={14} />}>
                    Permissions
                </Tab>
            </TabList>
        </TabProvider>
    )
}

export function RbacRoleDetail() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const user = useCurrentUser()
    const { roleKind: kind = '', roleSlug: slug = '' } = useParams()

    const [role, setRole] = useState<Role | null>(null)
    const [catalog, setCatalog] = useState<PermissionChoice[]>([])
    const [loading, setLoading] = useState(true)
    const [notFound, setNotFound] = useState(false)
    const [confirmDelete, setConfirmDelete] = useState(false)
    const [busy, setBusy] = useState(false)

    const load = useCallback(
        async (signal?: AbortSignal) => {
            const [r, c] = await Promise.all([getRole(kind, slug, signal), getRolePermissions(kind, signal)])
            if (r.aborted || c.aborted) {
                return
            }
            setLoading(false)
            if (!r.result || !r.data) {
                setNotFound(true)
                return
            }
            setRole(r.data)
            setCatalog(c.result && c.data ? c.data.permissions : [])
        },
        [kind, slug],
    )
    useAbortableEffect((signal) => void load(signal), [load])

    const mayEdit = role !== null && !role.builtin && canEditRole(user)
    const mayDelete = role !== null && !role.builtin && canDeleteRole(user)
    const mayDuplicate = canCreateRole(user)

    const actions = (disabled: boolean) => (
        <Flex gap="spacing-2">
            {mayDuplicate && (
                <Button
                    view="outlined"
                    disabled={disabled}
                    qa="role-duplicate"
                    onClick={() =>
                        navigate(`/rbac/roles/-/new?from=${encodeURIComponent(kind)}/${encodeURIComponent(slug)}`)
                    }
                >
                    <Button.Icon>
                        <Copy />
                    </Button.Icon>
                    Duplicate
                </Button>
            )}
            {(disabled || mayEdit) && (
                <Button
                    view="outlined"
                    disabled={disabled}
                    qa="role-edit"
                    onClick={() => navigate(`${roleHref(kind, slug)}/edit`)}
                >
                    <Button.Icon>
                        <Pencil />
                    </Button.Icon>
                    Edit
                </Button>
            )}
            {(disabled || mayDelete) && (
                <Button view="outlined" disabled={disabled} qa="role-delete" onClick={() => setConfirmDelete(true)}>
                    <Button.Icon>
                        <TrashBin />
                    </Button.Icon>
                    Delete
                </Button>
            )}
        </Flex>
    )

    if (loading) {
        return (
            <Page
                crumbs={[{ text: 'Roles', href: '/rbac/roles', icon: Key }]}
                loading
                loadingAs="crumb"
                tabs={<RoleTabs />}
                actions={actions(true)}
            >
                <Flex direction="column" gap="spacing-2">
                    <SectionSkeleton title="Common" rows={5} />
                    <Section title="Permissions" flush>
                        <TableSkeleton columns={permissionColumns} rows={6} />
                    </Section>
                </Flex>
            </Page>
        )
    }

    if (notFound || !role) {
        return (
            <Page crumbs={[{ text: 'Roles', href: '/rbac/roles', icon: Key }, { text: 'Not found' }]}>
                <EmptyState
                    reason="not-found"
                    size="m"
                    title="Role not found"
                    description="It may have been deleted, or the link may be wrong."
                    actions={[{ text: 'Back to roles', onClick: () => navigate('/rbac/roles') }]}
                />
            </Page>
        )
    }

    return (
        <Page
            crumbs={[{ text: 'Roles', href: '/rbac/roles', icon: Key }, { text: role.name }]}
            tabs={<RoleTabs />}
            actions={actions(false)}
        >
            <ManagedAlert
                manager={role.manager}
                what="role"
                unmanage={
                    mayEdit
                        ? { call: () => unmanageRole(kind, slug), done: () => setRole({ ...role, manager: undefined }) }
                        : undefined
                }
            />
            <Flex direction="column" gap="spacing-2">
                <Section title="Common">
                    <DefinitionList responsive>
                        <DefinitionList.Item name="Name">
                            <Flex gap="spacing-2" alignItems="center">
                                {role.name}
                                {role.builtin && <Label theme="info">Built-in</Label>}
                            </Flex>
                        </DefinitionList.Item>
                        <DefinitionList.Item name="Slug">{role.slug}</DefinitionList.Item>
                        <DefinitionList.Item name="Type">
                            <RoleKindLabel kind={role.type} />
                        </DefinitionList.Item>
                        <DefinitionList.Item name="Description">{role.description || DASH}</DefinitionList.Item>
                        <DefinitionList.Item name="Bindings">
                            {bindingCountText(role.binding_count)}
                        </DefinitionList.Item>
                        {!!role.created_at && (
                            <DefinitionList.Item name="Created">
                                <Timestamp value={role.created_at} />
                            </DefinitionList.Item>
                        )}
                        {!!role.updated_at && (
                            <DefinitionList.Item name="Updated">
                                <Timestamp value={role.updated_at} />
                            </DefinitionList.Item>
                        )}
                    </DefinitionList>
                </Section>
                <Section
                    title="Permissions"
                    flush
                    note={
                        role.builtin ? 'A built-in role cannot be changed. Duplicate it to make your own.' : undefined
                    }
                >
                    <PermissionTable qa="role-permissions" rows={permissionRows(role.permissions, catalog)} />
                </Section>
            </Flex>

            <ConfirmDialog
                open={confirmDelete}
                caption={`Delete role ${role.name}?`}
                loading={busy}
                onConfirm={async () => {
                    setBusy(true)
                    const response = await deleteRole(kind, slug)
                    setBusy(false)
                    toast(response)
                    if (response.result) {
                        navigate('/rbac/roles')
                    }
                }}
                onClose={() => setConfirmDelete(false)}
            >
                <Text variant="body-1">
                    {role.binding_count > 0
                        ? `The role has ${bindingCountText(role.binding_count)}. Each of them is revoked with the role, and everyone who held it loses what it gave.`
                        : 'Nobody holds the role.'}
                </Text>
            </ConfirmDialog>
        </Page>
    )
}
