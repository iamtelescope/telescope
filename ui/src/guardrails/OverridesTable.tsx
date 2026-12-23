import { useMemo, type MouseEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Flex, Icon, Label, Link, Text, TextInput } from '@gravity-ui/uikit'
import { Database, Magnifier, Pencil, PlugConnection, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { GuardrailOverride } from '@/api/guardrails'
import type { ServerList } from '@/app/useServerList'
import { EmptyState, emptyReason } from '@/components/common/EmptyState'
import { ManagedLabel } from '@/components/common/ManagedLabel'
import { TablePagination } from '@/components/common/TablePagination'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { Section } from '@/components/layout/Section'
import styles from '@/components/common/tableColumns.module.css'
import own from './OverridesTable.module.css'
import { entityType } from './limitsMath'
import { overrideText, type OverrideKey } from './overrideForm'

const VALUE_COLUMNS: { key: OverrideKey; name: string }[] = [
    { key: 'max_concurrent_per_user', name: 'Concurrent' },
    { key: 'rate_per_user', name: 'Rate' },
    { key: 'timeout', name: 'Timeout' },
    { key: 'max_time_range', name: 'Longest range' },
    { key: 'mcp_logs_max_rows', name: 'MCP rows' },
    { key: 'mcp_logs_max_bytes', name: 'MCP answer' },
    { key: 'max_streams_per_user', name: 'Streams' },
    { key: 'max_stream_bytes_per_minute', name: 'Stream data' },
    { key: 'max_stream_targets', name: 'Stream containers' },
]

type First = 'subject' | 'resource'

interface OverridesTableProps {
    title: string
    note: ReactNode
    actions?: ReactNode
    list: ServerList<GuardrailOverride>
    /** Who on a connection's or source's tab; where on a user's or service account's page. */
    first: First
    qa: string
    emptyText: string
    onEdit?: (o: GuardrailOverride) => void
    onDelete?: (o: GuardrailOverride) => void
}

function skeletonColumns(first: First) {
    return [
        ...(first === 'subject'
            ? [{ id: 'subject', name: 'Who' }]
            : [
                  { id: 'resource', name: 'Entity' },
                  { id: 'type', name: 'Type', className: styles.shrink },
              ]),
        ...VALUE_COLUMNS.map(({ key, name }) => ({ id: key, name, className: styles.shrink })),
        { id: 'bypass_shared', name: 'Limits on everyone', className: styles.shrink },
    ]
}

/** The block before its first page: the same card, heading and column headings. */
export function OverridesTableSkeleton({ title, note, first }: { title: string; note: ReactNode; first: First }) {
    return (
        <Section title={title} note={note} flush>
            <TableSkeleton columns={skeletonColumns(first)} rows={3} />
        </Section>
    )
}

/** Overrides as one block: heading, filter, table and pages in a single card. */
export function OverridesTable({
    title,
    note,
    actions,
    list,
    first,
    qa,
    emptyText,
    onEdit,
    onDelete,
}: OverridesTableProps) {
    const navigate = useNavigate()

    const columns = useMemo<DataTableColumn<GuardrailOverride>[]>(() => {
        const follow = (href: string) => (event: MouseEvent<HTMLAnchorElement>) => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                return
            }
            event.preventDefault()
            navigate(href)
        }
        const subject: DataTableColumn<GuardrailOverride> = {
            id: 'subject',
            name: 'Who',
            template: (o) => {
                const sa = o.subject.kind === 'service_account'
                const href = sa ? `/service-accounts/${o.subject.name}` : `/rbac/users/${o.subject.name}`
                return (
                    <Flex gap="spacing-1" alignItems="center" wrap>
                        <Link href={href} onClick={follow(href)} qa={`override-row-${o.subject.name}`}>
                            {o.subject.name}
                        </Link>
                        {sa && <Label size="xs">service account</Label>}
                        <ManagedLabel manager={o.manager} />
                    </Flex>
                )
            },
        }
        const resource: DataTableColumn<GuardrailOverride> = {
            id: 'resource',
            name: 'Entity',
            template: (o) => {
                const href = `/${o.resource.kind === 'connection' ? 'connections' : 'sources'}/${o.resource.name}?tab=guardrails`
                return (
                    <Flex gap="spacing-1" alignItems="center">
                        <Icon data={o.resource.kind === 'connection' ? PlugConnection : Database} size={14} />
                        <Link href={href} onClick={follow(href)} qa={`override-row-${o.resource.name}`}>
                            {o.name || o.resource.name}
                        </Link>
                        <ManagedLabel manager={o.manager} />
                    </Flex>
                )
            },
        }
        const values = VALUE_COLUMNS.map(
            ({ key, name }): DataTableColumn<GuardrailOverride> => ({
                id: key,
                name,
                className: styles.shrink,
                meta: { shrink: true },
                template: (o) => {
                    const text = overrideText(o, key)
                    return text === null ? <Text color="hint">as on {o.resource.kind}</Text> : text
                },
            }),
        )
        const bypass: DataTableColumn<GuardrailOverride> = {
            id: 'bypass_shared',
            name: 'Limits on everyone',
            className: styles.shrink,
            meta: { shrink: true },
            template: (o) =>
                o.bypass_shared ? (
                    <Label theme="warning" size="xs">
                        not stopped
                    </Label>
                ) : (
                    <Text color="hint">apply</Text>
                ),
        }
        const rowActions: DataTableColumn<GuardrailOverride>[] =
            onEdit || onDelete
                ? [
                      {
                          id: 'actions',
                          name: '',
                          className: styles.shrink,
                          meta: { shrink: true },
                          template: (o) => (
                              <Flex gap="spacing-1">
                                  {onEdit && (
                                      <Button
                                          view="flat"
                                          size="s"
                                          onClick={() => onEdit(o)}
                                          qa={`override-edit-${o.subject.name}`}
                                          title="Edit"
                                      >
                                          <Button.Icon>
                                              <Pencil />
                                          </Button.Icon>
                                      </Button>
                                  )}
                                  {onDelete && (
                                      <Button
                                          view="flat"
                                          size="s"
                                          onClick={() => onDelete(o)}
                                          qa={`override-delete-${o.subject.name}`}
                                          title="Remove"
                                      >
                                          <Button.Icon>
                                              <TrashBin />
                                          </Button.Icon>
                                      </Button>
                                  )}
                              </Flex>
                          ),
                      },
                  ]
                : []
        const type: DataTableColumn<GuardrailOverride> = {
            id: 'type',
            name: 'Type',
            className: styles.shrink,
            meta: { shrink: true },
            template: (o) => <Text color="secondary">{entityType(o.resource.kind)}</Text>,
        }
        return [...(first === 'subject' ? [subject] : [resource, type]), ...values, bypass, ...rowActions]
    }, [navigate, first, onEdit, onDelete])

    if (list.loading) {
        return (
            <Section title={title} actions={actions} note={note} flush qa={qa}>
                <TableSkeleton columns={skeletonColumns(first)} rows={3} />
            </Section>
        )
    }

    return (
        <Section title={title} actions={actions} note={note} flush qa={qa}>
            {(list.total > 0 || list.search) && (
                <div className={own.filter}>
                    <TextInput
                        qa={`${qa}-filter`}
                        value={list.search}
                        onUpdate={list.setSearch}
                        placeholder={first === 'subject' ? 'Filter by who…' : 'Filter by entity…'}
                        size="s"
                        hasClear
                        startContent={<Icon data={Magnifier} size={14} className={own.filterIcon} />}
                    />
                </div>
            )}
            {list.items.length === 0 ? (
                <EmptyState
                    reason={emptyReason({ failed: list.failed, filtered: Boolean(list.search) })}
                    title={
                        list.failed
                            ? 'Could not load the overrides'
                            : list.search
                              ? 'No override matches the filter'
                              : emptyText
                    }
                />
            ) : (
                <DataTable
                    data={list.items}
                    columns={columns}
                    getRowId={(o) => `${o.resource.kind}:${o.resource.name}:${o.subject.name}`}
                />
            )}
            <TablePagination
                qa={qa}
                page={list.page}
                pageSize={list.pageSize}
                pageSizeOptions={list.pageSizeOptions}
                total={list.total}
                onPageChange={list.setPage}
                onPageSizeChange={list.setPageSize}
            />
        </Section>
    )
}
