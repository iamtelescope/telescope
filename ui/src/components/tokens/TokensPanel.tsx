import { useMemo, useState } from 'react'
import { Alert, Button, ClipboardButton, Flex, Label, Text, TextInput } from '@gravity-ui/uikit'
import { Plus, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import { expiresWithin, isExpired, type ApiToken, type CreateTokenInput } from '@/api/apitokens'
import type { UIResponse } from '@/api/http'
import type { ListParams, Page } from '@/api/listing'
import { Timestamp } from '@/components/common/Timestamp'
import { useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { DataTableCard } from '@/components/common/DataTableCard'
import { TokenForm } from './TokenForm'
import { describeAccess, describeScope, EXPIRY_WARNING_DAYS } from './tokenScopes'
import styles from '@/components/common/tableColumns.module.css'

/** The columns marked `sort: true` below -- what the token lists order by. */
const SORT_KEYS = ['name', 'created'] as const

const DASH = '—'

function Expiry({ token }: { token: ApiToken }) {
    if (!token.expires_at) {
        return <>Never</>
    }
    if (isExpired(token)) {
        return (
            <Label theme="danger">
                Expired <Timestamp value={token.expires_at} />
            </Label>
        )
    }
    if (expiresWithin(token, EXPIRY_WARNING_DAYS)) {
        return (
            <Label theme="warning">
                <Timestamp value={token.expires_at} />
            </Label>
        )
    }
    return <Timestamp value={token.expires_at} />
}

const columns: DataTableColumn<ApiToken>[] = [
    {
        id: 'name',
        name: 'Name',
        meta: { sort: true },
        template: (token) => (
            <Flex direction="column">
                <Text variant="body-1">{token.name}</Text>
                <Text variant="code-1" color="secondary">
                    {token.prefix}…
                </Text>
            </Flex>
        ),
    },
    {
        id: 'access',
        name: 'Access',
        template: (token) => (
            <span title={token.scopes.map(describeScope).join('\n') || undefined}>{describeAccess(token)}</span>
        ),
    },
    {
        id: 'expires',
        name: 'Expires',
        width: 190,
        className: styles.shrink,
        meta: { shrink: true },
        template: (token) => <Expiry token={token} />,
    },
    {
        id: 'last_used',
        name: 'Last used',
        width: 175,
        className: styles.shrink,
        meta: { shrink: true },
        template: (token) => (token.last_used_at ? <Timestamp value={token.last_used_at} /> : DASH),
    },
    {
        id: 'created',
        name: 'Created',
        width: 175,
        className: styles.shrink,
        meta: { sort: true, shrink: true },
        // Server sends UTC as 2006-01-02T15:04:05Z.
        template: (token) => <Timestamp value={token.created} />,
    },
]

function pluraliseRemove(count: number): string {
    return count === 1 ? 'Remove 1 token' : `Remove ${count} tokens`
}

interface TokensPanelProps {
    /** The page-size memory key -- see useServerList's `table`. */
    table: string
    qa: string
    /** Whose tokens these are, as the form's sentences name them: "you", "this service account". */
    owner: string
    /** False lists the tokens read-only: no create, no remove. */
    editable: boolean
    /** Set when new tokens may not be issued, saying why; removing stays possible. */
    createBlocked?: string
    list: (params: ListParams, signal: AbortSignal) => Promise<UIResponse<Page<ApiToken>>>
    create: (input: CreateTokenInput) => Promise<UIResponse<ApiToken>>
    remove: (slugs: string[]) => Promise<UIResponse<never>>
}

/**
 * One owner's API tokens: the list, creating one (whose secret is shown exactly
 * once), and removing them. The same panel serves a person's own tokens and a
 * service account's.
 */
export function TokensPanel({
    table,
    qa,
    owner,
    editable,
    createBlocked,
    list: fetch,
    create,
    remove,
}: TokensPanelProps) {
    const toast = useResponseToast()

    // In the component, not the URL: the settings panel opens over whatever
    // page is behind it, and an account's tab shares its page with other lists.
    const list = useServerList({
        table,
        fetch,
        defaultSort: 'created',
        defaultOrder: 'desc',
        sortKeys: SORT_KEYS,
        inUrl: false,
    })
    const [creating, setCreating] = useState(false)
    // Raw token from the create response. Shown exactly once: the server keeps
    // only a hash and can never return it again.
    const [createdToken, setCreatedToken] = useState('')
    const [deleting, setDeleting] = useState(false)
    const [selectedIds, setSelectedIds] = useState<string[]>([])
    const [confirmOpen, setConfirmOpen] = useState(false)

    // Only what is on screen: a selection made on another page must not be
    // deleted from under a page that no longer shows it.
    const selectedTokens = useMemo(
        () => list.items.filter((token) => selectedIds.includes(token.slug)),
        [list.items, selectedIds],
    )

    const handleDelete = async () => {
        setDeleting(true)
        const response = await remove(selectedTokens.map((token) => token.slug))
        setDeleting(false)
        setConfirmOpen(false)
        toast(response)
        if (response.result) {
            setSelectedIds([])
            list.reload()
        }
    }

    if (createdToken) {
        return (
            <Flex direction="column" gap="spacing-4">
                <Alert
                    theme="warning"
                    message="Copy this token now — it is stored hashed and will never be shown again."
                />
                <Flex gap="spacing-2" alignItems="center">
                    <TextInput value={createdToken} readOnly qa={`${qa}-secret`} />
                    <ClipboardButton text={createdToken} size="l" />
                </Flex>
                <Flex justifyContent="flex-end">
                    <Button
                        view="action"
                        onClick={() => {
                            setCreatedToken('')
                            setCreating(false)
                        }}
                    >
                        Done
                    </Button>
                </Flex>
            </Flex>
        )
    }

    if (creating) {
        return (
            <TokenForm
                owner={owner}
                create={create}
                onCreated={(token) => {
                    setCreatedToken(token.token ?? '')
                    list.reload()
                }}
                onCancel={() => setCreating(false)}
            />
        )
    }

    return (
        <Flex direction="column" gap="spacing-3">
            {editable && (
                <Flex gap="spacing-2" justifyContent="flex-end">
                    <Button
                        view="action"
                        size="s"
                        onClick={() => setCreating(true)}
                        qa={`${qa}-create`}
                        disabled={Boolean(createBlocked)}
                        title={createBlocked}
                    >
                        <Button.Icon>
                            <Plus />
                        </Button.Icon>
                        Create
                    </Button>
                    <Button
                        view="outlined"
                        size="s"
                        disabled={selectedTokens.length === 0}
                        onClick={() => setConfirmOpen(true)}
                    >
                        <Button.Icon>
                            <TrashBin />
                        </Button.Icon>
                        Remove
                    </Button>
                </Flex>
            )}

            <DataTableCard
                qa={qa}
                loading={list.loading}
                refreshing={list.refreshing}
                columns={columns}
                skeletonRows={3}
                isEmpty={list.items.length === 0}
                failed={list.failed}
                emptyText={
                    list.failed
                        ? 'Could not load API tokens'
                        : list.search
                          ? 'No API tokens match the filter'
                          : 'No API tokens found'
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
                    selectedIds={editable ? selectedIds : undefined}
                    onSelectionChange={setSelectedIds}
                    sortState={list.sortState}
                    onSortStateChange={list.setSortState}
                    disableDataSorting
                />
            </DataTableCard>

            <ConfirmDialog
                open={confirmOpen}
                caption={pluraliseRemove(selectedTokens.length) + '?'}
                loading={deleting}
                onConfirm={handleDelete}
                onClose={() => setConfirmOpen(false)}
            >
                <Flex direction="column" gap="spacing-3">
                    <Text variant="body-1">
                        Anything authenticating with {selectedTokens.length === 1 ? 'this token' : 'these tokens'} will
                        stop working immediately. This cannot be undone.
                    </Text>
                    <Flex gap="spacing-1" wrap>
                        {selectedTokens.map((token) => (
                            <Label key={token.slug} theme="danger">
                                {token.name}
                            </Label>
                        ))}
                    </Flex>
                </Flex>
            </ConfirmDialog>
        </Flex>
    )
}
