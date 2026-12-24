import { useMemo, useState } from 'react'
import { Button, Flex, Label, Text } from '@gravity-ui/uikit'
import { Pencil, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { isExpired } from '@/api/apitokens'
import { listMcpConnections, revokeMcpConnection, type McpConnection } from '@/api/oauth'
import { Timestamp } from '@/components/common/Timestamp'
import { useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { DataTableCard } from '@/components/common/DataTableCard'
import { describeScope } from '@/components/tokens/tokenScopes'
import { clientHost, describeReach, setTitle } from '@/pages/oauth/consent'
import { McpConnectGuide } from './McpConnectGuide'
import { McpConnectionDialog } from './McpConnectionDialog'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what the endpoint orders by. */
const SORT_KEYS = ['name', 'created'] as const

const DASH = '—'

/** Who holds the connection: a client that names itself, or some program on the user's machine. */
function clientLine(connection: McpConnection): string {
    if (connection.cli) {
        return 'telescopectl'
    }
    if (connection.builtin) {
        return 'Local program'
    }
    return clientHost(connection.client_id) || connection.client_id
}

function Until({ connection }: { connection: McpConnection }) {
    if (!connection.expires_at) {
        return <>No end</>
    }
    if (isExpired(connection)) {
        return (
            <Label theme="danger">
                Ended <Timestamp value={connection.expires_at} />
            </Label>
        )
    }
    return <Timestamp value={connection.expires_at} />
}

/**
 * The MCP clients the user has let in: the way to change what one may do, and
 * the way to throw one out. A connection is made at the consent screen, from
 * the client; after that only its owner changes it, here.
 */
export function McpConnectionsSettings() {
    const toast = useResponseToast()
    // In the component, not the URL: the settings panel opens over whatever
    // page is behind it.
    const list = useServerList({
        table: 'mcp-connections',
        fetch: listMcpConnections,
        defaultSort: 'created',
        defaultOrder: 'desc',
        sortKeys: SORT_KEYS,
        inUrl: false,
    })
    const [revoking, setRevoking] = useState<McpConnection | null>(null)
    const [editing, setEditing] = useState<McpConnection | null>(null)
    const [busy, setBusy] = useState(false)

    const columns = useMemo<DataTableColumn<McpConnection>[]>(
        () => [
            {
                id: 'name',
                name: 'Client',
                meta: { sort: true },
                template: (c) => (
                    <Flex direction="column">
                        <Text variant="body-1">{c.name}</Text>
                        <Text variant="body-1" color="secondary">
                            {clientLine(c)}
                        </Text>
                    </Flex>
                ),
            },
            {
                id: 'access',
                name: 'Access',
                template: (c) => (
                    <Flex direction="column" title={c.scopes.map(describeScope).join('\n') || undefined}>
                        <Text variant="body-1">{setTitle(c.set)}</Text>
                        <Text variant="body-1" color="secondary">
                            {describeReach(c)}
                        </Text>
                    </Flex>
                ),
            },
            {
                id: 'until',
                name: 'Access until',
                width: 175,
                className: styles.shrink,
                meta: { shrink: true },
                template: (c) => <Until connection={c} />,
            },
            {
                id: 'last_used',
                name: 'Last used',
                width: 175,
                className: styles.shrink,
                meta: { shrink: true },
                template: (c) => (c.last_used_at ? <Timestamp value={c.last_used_at} /> : DASH),
            },
            {
                id: 'created',
                name: 'Created',
                width: 175,
                className: styles.shrink,
                meta: { sort: true, shrink: true },
                template: (c) => <Timestamp value={c.created_at} />,
            },
            {
                id: 'actions',
                name: '',
                width: 170,
                className: styles.shrink,
                meta: { shrink: true },
                template: (c) => (
                    <Flex gap="spacing-2">
                        <Button view="outlined" size="s" onClick={() => setEditing(c)} qa="mcp-connection-edit">
                            <Button.Icon>
                                <Pencil />
                            </Button.Icon>
                            Edit
                        </Button>
                        <Button view="outlined" size="s" onClick={() => setRevoking(c)} qa="mcp-connection-revoke">
                            <Button.Icon>
                                <TrashBin />
                            </Button.Icon>
                            Revoke
                        </Button>
                    </Flex>
                ),
            },
        ],
        [],
    )

    const revoke = async () => {
        if (!revoking) {
            return
        }
        setBusy(true)
        const response = await revokeMcpConnection(revoking.slug)
        setBusy(false)
        setRevoking(null)
        toast(response)
        // Reloaded on a refusal too: the usual reason is that the connection is
        // already gone, and the row should go with it.
        list.reload()
    }

    return (
        <Flex direction="column" gap="spacing-3">
            <Text variant="body-1" color="secondary">
                Programs you allowed to use Telescope as you: MCP clients and sign-ins of telescopectl. A connection is
                made from the client; here you can change what one may do, or end it.
            </Text>
            <McpConnectGuide />
            <DataTableCard
                qa="mcp-connections-table"
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                skeletonRows={3}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load MCP connections'
                        : list.search
                          ? 'No MCP connections match the filter'
                          : 'No MCP connections'
                }
                search={list.search}
                onSearch={list.setSearch}
                searchPlaceholder="Filter by name…"
                pagination={{
                    page: list.page,
                    pageSize: list.pageSize,
                    pageSizeOptions: list.pageSizeOptions,
                    total: list.total,
                    onPageChange: list.setPage,
                    onPageSizeChange: list.setPageSize,
                }}
            >
                <DataTable
                    data={list.items}
                    columns={columns}
                    getRowId={(item) => item.slug}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>

            {editing && (
                <McpConnectionDialog
                    connection={editing}
                    onClose={() => setEditing(null)}
                    onSaved={() => {
                        setEditing(null)
                        list.reload()
                    }}
                />
            )}

            <ConfirmDialog
                open={revoking !== null}
                caption="Revoke this connection?"
                confirmText="Revoke"
                loading={busy}
                onConfirm={revoke}
                onClose={() => setRevoking(null)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        The client stops working immediately and has to ask for access again. This cannot be undone.
                    </Text>
                    <Flex>
                        <Label theme="danger">{revoking?.name}</Label>
                    </Flex>
                </Flex>
            </ConfirmDialog>
        </Flex>
    )
}
