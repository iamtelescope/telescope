import { useMemo, type MouseEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Flex, Icon, Label, Link, Progress, Text } from '@gravity-ui/uikit'
import { Database, PlugConnection } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { GuardrailUsage } from '@/api/guardrails'
import type { ServerList } from '@/app/useServerList'
import { DataTableCard } from '@/components/common/DataTableCard'
import styles from '@/components/common/tableColumns.module.css'
import { counterLabel, entityType, fillLevel, formatDuration, isRate } from './limitsMath'

const PROGRESS_THEME = { ok: 'success', warning: 'warning', danger: 'danger' } as const

function since(iso: string | null, now: number): string {
    if (!iso) {
        return '—'
    }
    return formatDuration(Math.max(0, Math.round((now - Date.parse(iso)) / 1000)) * 1000)
}

function until(iso: string | null, now: number): string {
    if (!iso) {
        return '—'
    }
    return formatDuration(Math.max(0, Math.ceil((Date.parse(iso) - now) / 1000)) * 1000)
}

interface UsageTableProps {
    list: ServerList<GuardrailUsage>
    /** Off on a connection's or source's own tab, where every row is about it. */
    showResource: boolean
    qa: string
    filters?: ReactNode
    filtered?: boolean
}

export function UsageTable({ list, showResource, qa, filters, filtered }: UsageTableProps) {
    const navigate = useNavigate()
    const now = Date.now()

    const columns = useMemo<DataTableColumn<GuardrailUsage>[]>(() => {
        const follow = (href: string) => (event: MouseEvent<HTMLAnchorElement>) => {
            if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                return
            }
            event.preventDefault()
            navigate(href)
        }
        const resource: DataTableColumn<GuardrailUsage> = {
            id: 'resource',
            name: 'Entity',
            width: 260,
            className: styles.shrink,
            meta: { shrink: true },
            template: (u) => {
                const href = `/${u.resource.kind === 'connection' ? 'connections' : 'sources'}/${u.resource.name}`
                return (
                    <Flex gap="spacing-1" alignItems="center">
                        <Icon data={u.resource.kind === 'connection' ? PlugConnection : Database} size={14} />
                        <Link href={`${href}?tab=guardrails`} onClick={follow(`${href}?tab=guardrails`)}>
                            {u.resource.name}
                        </Link>
                    </Flex>
                )
            },
        }
        return [
            ...(showResource
                ? [
                      resource,
                      {
                          id: 'type',
                          name: 'Type',
                          className: styles.shrink,
                          meta: { shrink: true },
                          template: (u: GuardrailUsage) => <Text color="secondary">{entityType(u.resource.kind)}</Text>,
                      },
                  ]
                : []),
            {
                id: 'counter',
                name: 'Limit',
                width: 230,
                className: styles.shrink,
                meta: { shrink: true },
                template: (u) => (
                    <Flex gap="spacing-1" alignItems="center" wrap>
                        {isRate(u.counter) && u.period_ms
                            ? `${counterLabel(u.counter)} (${formatDuration(u.period_ms)})`
                            : counterLabel(u.counter)}
                        {u.has_override && (
                            <Label size="xs" theme="info" qa="guardrail-usage-has_override">
                                override
                            </Label>
                        )}
                    </Flex>
                ),
            },
            {
                id: 'subject',
                name: 'Who',
                template: (u) => {
                    if (!u.subject) {
                        return <Text color="secondary">Everyone</Text>
                    }
                    const sa = u.subject.kind === 'service_account'
                    const href = sa ? `/service-accounts/${u.subject.name}` : `/rbac/users/${u.subject.name}`
                    return (
                        <Flex gap="spacing-1" alignItems="center" wrap>
                            <Link href={href} onClick={follow(href)} qa={`guardrail-usage-subject-${u.subject.name}`}>
                                {u.subject.name}
                            </Link>
                            {sa && <Label size="xs">service account</Label>}
                            {u.token_slugs.map((t) => (
                                <Label key={t} size="xs" theme="info">
                                    token {t}
                                </Label>
                            ))}
                        </Flex>
                    )
                },
            },
            {
                id: 'used',
                name: 'Used',
                width: 220,
                className: styles.shrink,
                meta: { shrink: true },
                template: (u) => (
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="body-1">
                            {u.used} / {u.limit}
                        </Text>
                        <Progress
                            size="xs"
                            value={Math.min(100, (u.used / Math.max(1, u.limit)) * 100)}
                            theme={PROGRESS_THEME[fillLevel(u.used, u.limit)]}
                        />
                    </Flex>
                ),
            },
            {
                id: 'time',
                name: 'Running / back in full',
                width: 190,
                className: styles.shrink,
                meta: { shrink: true },
                template: (u) =>
                    isRate(u.counter)
                        ? `back in ${until(u.reset_time, now)}`
                        : `oldest ${since(u.oldest_start_time, now)}`,
            },
        ]
    }, [navigate, showResource, now])

    return (
        <DataTableCard
            qa={qa}
            loading={list.loading}
            refreshing={list.refreshing}
            columns={columns}
            isEmpty={list.items.length === 0}
            failed={list.failed}
            filtered={filtered}
            emptyText={list.failed ? 'Could not load the counters' : 'No limit is in use right now'}
            search={showResource ? list.search : undefined}
            onSearch={showResource ? list.setSearch : undefined}
            searchPlaceholder="Filter by entity or who…"
            filters={filters}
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
                getRowId={(u) => `${u.resource.kind}:${u.resource.name}:${u.counter}:${u.subject?.name ?? ''}`}
            />
        </DataTableCard>
    )
}
