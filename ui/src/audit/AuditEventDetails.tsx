import { useMemo } from 'react'
import { Button, DefinitionList, Flex, Label, Text } from '@gravity-ui/uikit'
import { Xmark } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import type { AuditEvent } from '@/api/audit'
import { formatDateTime } from '@/app/datetime'
import { KindName } from './KindName'
import { displayValue, flattenChanges, type ChangeRow } from './changes'
import styles from './AuditLog.module.css'

interface AuditEventDetailsProps {
    event: AuditEvent
    onClose: () => void
}

function Value({ value }: { value: unknown }) {
    if (value === undefined) {
        return <Text color="hint">–</Text>
    }
    return <pre className={styles.value}>{displayValue(value)}</pre>
}

/** Everything a record holds, and what changed - one row per field, old beside new. */
export function AuditEventDetails({ event, onClose }: AuditEventDetailsProps) {
    const changes = useMemo(() => flattenChanges(event.changes), [event])
    const details = useMemo(() => Object.entries(event.details ?? {}), [event])

    const columns = useMemo<DataTableColumn<ChangeRow>[]>(
        () => [
            { id: 'path', name: 'Field', template: (r) => <Text variant="code-inline-2">{r.path}</Text> },
            {
                id: 'old',
                name: 'Before',
                template: (r) =>
                    r.note && r.old === undefined ? <Text color="hint">{r.note}</Text> : <Value value={r.old} />,
            },
            {
                id: 'new',
                name: 'After',
                template: (r) =>
                    r.note && r.new === undefined ? <Text color="hint">{r.note}</Text> : <Value value={r.new} />,
            },
        ],
        [],
    )

    const row = (name: string, value: string | number | null | undefined) =>
        value === null || value === undefined || value === '' ? null : (
            <DefinitionList.Item name={name}>{String(value)}</DefinitionList.Item>
        )

    return (
        <div className={styles.details} data-qa="audit-event-details">
            <Flex gap="spacing-3" alignItems="center" className={styles.header}>
                <Text variant="subheader-2">{event.action}</Text>
                {event.outcome === 'denied' && <Label theme="danger">denied</Label>}
                <Text color="secondary">{formatDateTime(event.time)}</Text>
                <Button view="flat" onClick={onClose} className={styles.close} qa="audit-event-close">
                    <Button.Icon>
                        <Xmark />
                    </Button.Icon>
                </Button>
            </Flex>
            <div className={styles.section}>
                <DefinitionList nameMaxWidth={160}>
                    {row('Reason', event.reason)}
                    <DefinitionList.Item name="Actor">
                        <KindName
                            kind={event.actor_kind}
                            name={
                                event.actor_kind === 'system' || event.actor_kind === 'anonymous'
                                    ? null
                                    : event.actor_name
                            }
                            extra={event.actor_id !== null ? `id ${event.actor_id}` : undefined}
                        />
                    </DefinitionList.Item>
                    {row('Token', event.token_slug && `${event.token_slug} (${event.token_prefix ?? ''}…)`)}
                    <DefinitionList.Item name="Target">
                        <KindName
                            kind={event.target_kind}
                            name={event.target_slug}
                            extra={event.target_id !== null ? `id ${event.target_id}` : undefined}
                        />
                    </DefinitionList.Item>
                    {!!event.subject_kind && (
                        <DefinitionList.Item name="Subject">
                            <KindName
                                kind={event.subject_kind}
                                name={event.subject_name}
                                extra={event.subject_id !== null ? `id ${event.subject_id}` : undefined}
                            />
                        </DefinitionList.Item>
                    )}
                    {row('Category', event.category)}
                    {row('Via', event.via)}
                    {row('Address', event.ip)}
                    {row('User-Agent', event.user_agent)}
                    {row('Request id', event.request_id)}
                    {details.map(([key, value]) => (
                        <DefinitionList.Item key={key} name={key}>
                            {displayValue(value)}
                        </DefinitionList.Item>
                    ))}
                </DefinitionList>
            </div>
            {changes.length > 0 && (
                <div className={styles.section}>
                    <Text variant="subheader-1" as="div" className={styles.sectionTitle}>
                        Changes
                    </Text>
                    <DataTable data={changes} columns={columns} qa="audit-event-changes" />
                </div>
            )}
        </div>
    )
}
