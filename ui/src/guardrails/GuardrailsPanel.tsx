import { useCallback, useState, type FormEvent, type MouseEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, DefinitionList, Link, NumberInput, Skeleton, Switch, Text } from '@gravity-ui/uikit'
import { ArrowsRotateRight, Check, Pencil } from '@gravity-ui/icons'

import {
    getConnectionGuardrails,
    getSourceGuardrails,
    listGuardrailUsage,
    updateGuardrails,
    type EffectiveGuardrails,
    type GuardrailResource,
    type GuardrailResourceKind,
    type Limits,
} from '@/api/guardrails'
import { unmanageGuardrails } from '@/api/unmanage'
import type { ListParams } from '@/api/listing'
import { useAppConfig } from '@/app/BootstrapProvider'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useNotify, useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import type { Unmanage } from '@/components/common/Unmanage'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { Section } from '@/components/layout/Section'
import { usePageLoading } from '@/components/layout/Page'
import { DurationInput } from './DurationInput'
import { EntityOverrides } from './EntityOverrides'
import { draftFromLimits, limitsFromDraft, type CountDraft, type LimitsDraft, type RateDraft } from './limitsForm'
import { bytesText, inEffect, limitText, mcpLogInEffect, mcpLogText, type LimitKey, type McpLogKey } from './limitsMath'
import { UsageTable } from './UsageTable'
import styles from './GuardrailsPanel.module.css'

interface GuardrailsPanelProps {
    kind: GuardrailResourceKind
    slug: string
    canEdit: boolean
    /** The global view_guardrail_usage permission: who holds the limits right now. */
    canSeeUsage: boolean
}

/** The server fields whose errors the form shows on a control. */
const SHOWN_FIELDS = [
    'max_concurrent',
    'rate.requests',
    'rate.period',
    'max_concurrent_per_user',
    'rate_per_user.requests',
    'rate_per_user.period',
    'timeout',
    'max_time_range',
    'mcp_logs_max_rows',
    'mcp_logs_max_bytes',
    'max_streams',
    'max_streams_per_user',
    'max_stream_bytes_per_minute',
    'max_stream_targets',
]

const GROUPS = ['Concurrent queries', 'Queries per period', 'Time', 'MCP log queries', 'Live log streams']

const EVERYONE = 'Everyone together'
const PER_USER = 'Per person or service account'
const RATE_NOTE = 'The whole allowance can be spent at once; it comes back evenly over the period.'

const MCP_NOTE = 'What one log query through MCP may return. A value here can only lower the maximum of the server.'
const MCP_LABELS: Record<McpLogKey, string> = {
    mcp_logs_max_rows: 'Most rows',
    mcp_logs_max_bytes: 'Largest answer',
}

const STREAMS_NOTE =
    'Live tails of logs. A stream is counted apart from the queries; opening one counts once against the queries per period.'
const STREAM_LABELS = {
    max_streams: 'Open streams, everyone together',
    max_streams_per_user: 'Open streams per person or service account',
    max_stream_bytes_per_minute: 'Data per stream',
    max_stream_targets: 'Containers per stream',
} as const
const STREAM_HINTS = {
    max_streams: 'Most streams open at one time on this ',
    max_streams_per_user: 'Most streams one person or service account may have open at one time.',
    max_stream_bytes_per_minute:
        'Over it the stream stays open: rows are skipped and the reader is told about the gap.',
    max_stream_targets: 'Most Docker containers or Kubernetes pod containers one stream follows.',
} as const

function concurrentNote(kind: GuardrailResourceKind): string {
    return kind === 'connection'
        ? 'Across every source on this connection.'
        : 'A query also has to fit the limits of its connection.'
}

function Group({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
    return (
        <div className={styles.group}>
            <Text variant="subheader-1" as="h3">
                {title}
            </Text>
            {note && (
                <Text variant="body-1" color="secondary" as="div">
                    {note}
                </Text>
            )}
            {children}
        </div>
    )
}

/** The Limits card before its data: its heading, its three groups, rows of skeleton. */
export function GuardrailsPanelSkeleton() {
    return (
        <div className={styles.columns}>
            <Section title="Guardrails">
                <div className={styles.groups}>
                    {GROUPS.map((title) => (
                        <Group key={title} title={title}>
                            <Skeleton className={styles.skeletonRow} />
                            <Skeleton className={styles.skeletonRow} />
                        </Group>
                    ))}
                </div>
            </Section>
        </div>
    )
}

/**
 * A connection's or source's limits: read-only until Edit is pressed, and who
 * holds them right now underneath.
 */
export function GuardrailsPanel({ kind, slug, canEdit, canSeeUsage }: GuardrailsPanelProps) {
    const toast = useResponseToast()
    const [limits, setLimits] = useState<Limits | null>(null)
    const [effective, setEffective] = useState<EffectiveGuardrails | null>(null)
    const [failed, setFailed] = useState(false)
    const [editing, setEditing] = useState(false)

    useAbortableEffect(
        (signal) => {
            void (async () => {
                if (kind === 'source') {
                    const response = await getSourceGuardrails(slug, signal)
                    if (response.aborted) {
                        return
                    }
                    if (!response.result || !response.data) {
                        setFailed(true)
                        toast(response)
                        return
                    }
                    setLimits(response.data.guardrails)
                    setEffective(response.data.effective)
                    return
                }
                const response = await getConnectionGuardrails(slug, signal)
                if (response.aborted) {
                    return
                }
                if (!response.result || !response.data) {
                    setFailed(true)
                    toast(response)
                    return
                }
                setLimits(response.data)
            })()
        },
        [kind, slug],
    )

    if (failed) {
        return (
            <Text variant="body-1" color="secondary">
                The limits could not be loaded.
            </Text>
        )
    }
    if (!limits) {
        return <GuardrailsPanelSkeleton />
    }

    const unmanage: Unmanage = {
        call: () => unmanageGuardrails(kind, slug),
        done: () => setLimits({ ...limits, manager: undefined }),
    }
    const showOverrides = canEdit || canSeeUsage
    return (
        <div className={styles.panel}>
            <div className={styles.columns}>
                {editing ? (
                    <GuardrailsForm
                        kind={kind}
                        slug={slug}
                        limits={limits}
                        effective={effective}
                        unmanage={unmanage}
                        onCancel={() => setEditing(false)}
                        onSaved={(saved, eff) => {
                            setLimits(saved)
                            if (eff) {
                                setEffective(eff)
                            }
                            setEditing(false)
                        }}
                    />
                ) : (
                    <GuardrailsSummary
                        kind={kind}
                        limits={limits}
                        effective={effective}
                        onEdit={canEdit ? () => setEditing(true) : undefined}
                        unmanage={canEdit ? unmanage : undefined}
                    />
                )}
                {showOverrides && <EntityOverrides kind={kind} slug={slug} base={limits} canEdit={canEdit} />}
            </div>
            {canSeeUsage && <InUseNow kind={kind} slug={slug} />}
        </div>
    )
}

function InEffectHint({
    limits,
    effective,
    field,
}: {
    limits: Limits
    effective: EffectiveGuardrails | null
    field: LimitKey | McpLogKey
}) {
    const navigate = useNavigate()
    const eff = !effective
        ? null
        : field === 'mcp_logs_max_rows' || field === 'mcp_logs_max_bytes'
          ? mcpLogInEffect(limits, effective, field)
          : inEffect(limits, effective, field)
    if (!eff) {
        return null
    }
    return (
        <Text variant="body-1" color="secondary" className={styles.hint} as="div" qa={`guardrails-in-effect-${field}`}>
            In effect: {eff.text}, set on {connectionLink(eff.from, navigate)}.
        </Text>
    )
}

function connectionLink(from: GuardrailResource, navigate: (href: string) => void): ReactNode {
    if (!from.name) {
        return 'its connection'
    }
    const href = `/connections/${from.name}?tab=guardrails`
    return (
        <>
            connection{' '}
            <Link
                href={href}
                onClick={(e: MouseEvent<HTMLAnchorElement>) => {
                    if (e.metaKey || e.ctrlKey || e.shiftKey || e.button !== 0) {
                        return
                    }
                    e.preventDefault()
                    navigate(href)
                }}
            >
                {from.name}
            </Link>
        </>
    )
}

interface SummaryProps {
    kind: GuardrailResourceKind
    limits: Limits
    effective: EffectiveGuardrails | null
    /** Unset without the edit permission: the limits are read-only then. */
    onEdit?: () => void
    unmanage?: Unmanage
}

function GuardrailsSummary({ kind, limits, effective, onEdit, unmanage }: SummaryProps) {
    const serverMax = useAppConfig().mcp_logs
    const mcpItem = (field: McpLogKey) => (
        <DefinitionList.Item name={MCP_LABELS[field]}>
            <div>
                <Text variant="body-1" qa={`guardrails-value-${field}`}>
                    {mcpLogText(
                        field,
                        limits[field],
                        field === 'mcp_logs_max_rows' ? serverMax.max_rows : serverMax.max_bytes,
                    )}
                </Text>
                <InEffectHint limits={limits} effective={effective} field={field} />
            </div>
        </DefinitionList.Item>
    )
    const item = (field: LimitKey, name: string) => (
        <DefinitionList.Item name={name}>
            <div>
                <Text variant="body-1" qa={`guardrails-value-${field}`}>
                    {limitText(limits, field)}
                </Text>
                <InEffectHint limits={limits} effective={effective} field={field} />
            </div>
        </DefinitionList.Item>
    )
    return (
        <Section
            title="Guardrails"
            qa="guardrails-summary"
            actions={
                onEdit && (
                    <Button view="outlined" onClick={onEdit} qa="guardrails-edit">
                        <Button.Icon>
                            <Pencil />
                        </Button.Icon>
                        Edit
                    </Button>
                )
            }
        >
            <ManagedAlert manager={limits.manager} what="set of guardrails" unmanage={unmanage} />
            <div className={styles.groups}>
                <Group title="Concurrent queries" note={concurrentNote(kind)}>
                    <DefinitionList responsive>
                        {item('max_concurrent', EVERYONE)}
                        {item('max_concurrent_per_user', PER_USER)}
                    </DefinitionList>
                </Group>
                <Group title="Queries per period" note={RATE_NOTE}>
                    <DefinitionList responsive>
                        {item('rate', EVERYONE)}
                        {item('rate_per_user', PER_USER)}
                    </DefinitionList>
                </Group>
                <Group title="Time">
                    <DefinitionList responsive>
                        {item('timeout', 'Query timeout')}
                        {item('max_time_range', 'Longest time range')}
                    </DefinitionList>
                </Group>
                <Group title="MCP log queries" note={MCP_NOTE}>
                    <DefinitionList responsive>
                        {mcpItem('mcp_logs_max_rows')}
                        {mcpItem('mcp_logs_max_bytes')}
                    </DefinitionList>
                </Group>
                <Group title="Live log streams" note={STREAMS_NOTE}>
                    <DefinitionList responsive>
                        {item('max_streams', STREAM_LABELS.max_streams)}
                        {item('max_streams_per_user', STREAM_LABELS.max_streams_per_user)}
                        {item('max_stream_bytes_per_minute', STREAM_LABELS.max_stream_bytes_per_minute)}
                        {item('max_stream_targets', STREAM_LABELS.max_stream_targets)}
                    </DefinitionList>
                </Group>
            </div>
        </Section>
    )
}

interface FormProps {
    unmanage: Unmanage
    kind: GuardrailResourceKind
    slug: string
    limits: Limits
    effective: EffectiveGuardrails | null
    onCancel: () => void
    onSaved: (limits: Limits, effective: EffectiveGuardrails | null) => void
}

function GuardrailsForm({ kind, slug, limits, effective, unmanage, onCancel, onSaved }: FormProps) {
    const toast = useResponseToast()
    const notify = useNotify()
    const serverMax = useAppConfig().mcp_logs
    const [draft, setDraft] = useState<LimitsDraft>(() => draftFromLimits(limits))
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)
    usePageLoading(saving)

    const patch = (next: Partial<LimitsDraft>) => setDraft((d) => ({ ...d, ...next }))
    const typed = limitsFromDraft(draft)

    const save = async (event: FormEvent) => {
        event.preventDefault()
        setErrors({})
        setSaving(true)
        const response = await updateGuardrails(kind, slug, typed)
        if (response.result && !response.validation.result) {
            setSaving(false)
            setErrors(response.validation.fields)
            toast(response, SHOWN_FIELDS)
            return
        }
        if (!response.result || !response.data) {
            setSaving(false)
            toast(response)
            return
        }
        let fresh: EffectiveGuardrails | null = null
        if (kind === 'source') {
            const next = await getSourceGuardrails(slug)
            if (next.result && next.data) {
                fresh = next.data.effective
            }
        }
        setSaving(false)
        notify('Guardrails saved')
        onSaved(response.data, fresh)
    }

    const countRow = (
        field:
            | 'maxConcurrent'
            | 'maxConcurrentPerUser'
            | 'maxStreams'
            | 'maxStreamsPerUser'
            | 'maxStreamKiBPerMinute'
            | 'maxStreamTargets',
        key: LimitKey,
        label: string,
        extra?: { unit?: string; hint?: string; decimal?: boolean },
    ) => {
        const c: CountDraft = draft[field]
        return (
            <FormField label={label} error={errors[key]} qa={`guardrails-${key}`}>
                {(id) => (
                    <>
                        <div className={styles.row}>
                            <NumberInput
                                id={id}
                                className={styles.number}
                                value={c.on ? c.value : null}
                                onUpdate={(value) => patch({ [field]: { ...c, value } })}
                                min={1}
                                allowDecimal={extra?.decimal}
                                disabled={!c.on}
                                validationState={errors[key] ? 'invalid' : undefined}
                            />
                            {extra?.unit && <Text color="secondary">{extra.unit}</Text>}
                            <Switch
                                checked={!c.on}
                                onUpdate={(noLimit) => patch({ [field]: { ...c, on: !noLimit } })}
                                content="No limit"
                            />
                        </div>
                        {extra?.hint && (
                            <Text variant="body-1" color="secondary" className={styles.hint} as="div">
                                {extra.hint}
                            </Text>
                        )}
                        <InEffectHint limits={typed} effective={effective} field={key} />
                    </>
                )}
            </FormField>
        )
    }

    const rateRow = (field: 'rate' | 'ratePerUser', key: LimitKey, label: string) => {
        const r: RateDraft = draft[field]
        const err = errors[`${key}.requests`] ?? errors[`${key}.period`]
        return (
            <FormField label={label} error={err} qa={`guardrails-${key}`}>
                {(id) => (
                    <>
                        <div className={styles.row}>
                            <NumberInput
                                id={id}
                                className={styles.number}
                                value={r.on ? r.requests : null}
                                onUpdate={(requests) => patch({ [field]: { ...r, requests } })}
                                min={1}
                                disabled={!r.on}
                                validationState={errors[`${key}.requests`] ? 'invalid' : undefined}
                            />
                            <Text color="secondary">per</Text>
                            <DurationInput
                                valueMs={r.periodMs}
                                onChange={(periodMs) => patch({ [field]: { ...r, periodMs } })}
                                disabled={!r.on}
                                invalid={Boolean(errors[`${key}.period`])}
                                qa={`guardrails-${key}-period`}
                            />
                            <Switch
                                checked={!r.on}
                                onUpdate={(noLimit) => patch({ [field]: { ...r, on: !noLimit } })}
                                content="No limit"
                            />
                        </div>
                        <InEffectHint limits={typed} effective={effective} field={key} />
                    </>
                )}
            </FormField>
        )
    }

    return (
        <form onSubmit={save} className={styles.panel} data-qa="guardrails-form">
            <Section
                title="Guardrails"
                actions={
                    <>
                        <Button view="flat" onClick={onCancel} disabled={saving} qa="guardrails-cancel">
                            Cancel
                        </Button>
                        <SubmitButton
                            view="action"
                            type="submit"
                            loading={saving}
                            icon={<Check />}
                            qa="guardrails-save"
                        >
                            Save
                        </SubmitButton>
                    </>
                }
            >
                <ManagedAlert manager={limits.manager} what="set of guardrails" unmanage={unmanage} />
                <div className={styles.groups}>
                    <Group title="Concurrent queries" note={concurrentNote(kind)}>
                        <div className={styles.fields}>
                            {countRow('maxConcurrent', 'max_concurrent', EVERYONE)}
                            {countRow('maxConcurrentPerUser', 'max_concurrent_per_user', PER_USER)}
                        </div>
                    </Group>
                    <Group title="Queries per period" note={RATE_NOTE}>
                        <div className={styles.fields}>
                            {rateRow('rate', 'rate', EVERYONE)}
                            {rateRow('ratePerUser', 'rate_per_user', PER_USER)}
                        </div>
                    </Group>
                    <Group title="Time">
                        <div className={styles.fields}>
                            <FormField label="Query timeout" error={errors.timeout} required qa="guardrails-timeout">
                                {(id) => (
                                    <>
                                        <DurationInput
                                            id={id}
                                            valueMs={draft.timeoutMs}
                                            onChange={(timeoutMs) => patch({ timeoutMs })}
                                            invalid={Boolean(errors.timeout)}
                                        />
                                        <InEffectHint limits={typed} effective={effective} field="timeout" />
                                    </>
                                )}
                            </FormField>
                            <FormField
                                label="Longest time range"
                                error={errors.max_time_range}
                                qa="guardrails-max_time_range"
                            >
                                {(id) => (
                                    <>
                                        <div className={styles.row}>
                                            <DurationInput
                                                id={id}
                                                valueMs={draft.maxTimeRange.ms}
                                                onChange={(ms) =>
                                                    patch({ maxTimeRange: { ...draft.maxTimeRange, ms } })
                                                }
                                                disabled={!draft.maxTimeRange.on}
                                                invalid={Boolean(errors.max_time_range)}
                                            />
                                            <Switch
                                                checked={!draft.maxTimeRange.on}
                                                onUpdate={(noLimit) =>
                                                    patch({ maxTimeRange: { ...draft.maxTimeRange, on: !noLimit } })
                                                }
                                                content="No limit"
                                            />
                                        </div>
                                        <InEffectHint limits={typed} effective={effective} field="max_time_range" />
                                    </>
                                )}
                            </FormField>
                        </div>
                    </Group>
                    <Group title="MCP log queries" note={MCP_NOTE}>
                        <div className={styles.fields}>
                            <FormField
                                label={MCP_LABELS.mcp_logs_max_rows}
                                error={errors.mcp_logs_max_rows}
                                qa="guardrails-mcp_logs_max_rows"
                            >
                                {(id) => (
                                    <>
                                        <div className={styles.row}>
                                            <NumberInput
                                                id={id}
                                                className={styles.number}
                                                value={draft.mcpLogsMaxRows}
                                                onUpdate={(mcpLogsMaxRows) => patch({ mcpLogsMaxRows })}
                                                min={1}
                                                validationState={errors.mcp_logs_max_rows ? 'invalid' : undefined}
                                            />
                                            <Text color="secondary">rows</Text>
                                        </div>
                                        <Text variant="body-1" color="secondary" className={styles.hint} as="div">
                                            {serverMax.max_rows > 0
                                                ? `Empty is the maximum of the server: ${serverMax.max_rows}.`
                                                : 'Empty is the maximum of the server.'}
                                        </Text>
                                        <InEffectHint limits={typed} effective={effective} field="mcp_logs_max_rows" />
                                    </>
                                )}
                            </FormField>
                            <FormField
                                label={MCP_LABELS.mcp_logs_max_bytes}
                                error={errors.mcp_logs_max_bytes}
                                qa="guardrails-mcp_logs_max_bytes"
                            >
                                {(id) => (
                                    <>
                                        <div className={styles.row}>
                                            <NumberInput
                                                id={id}
                                                className={styles.number}
                                                value={draft.mcpLogsMaxKiB}
                                                onUpdate={(mcpLogsMaxKiB) => patch({ mcpLogsMaxKiB })}
                                                min={1}
                                                allowDecimal
                                                validationState={errors.mcp_logs_max_bytes ? 'invalid' : undefined}
                                            />
                                            <Text color="secondary">KiB</Text>
                                        </div>
                                        <Text variant="body-1" color="secondary" className={styles.hint} as="div">
                                            {serverMax.max_bytes > 0
                                                ? `Empty is the maximum of the server: ${bytesText(serverMax.max_bytes)}.`
                                                : 'Empty is the maximum of the server.'}
                                        </Text>
                                        <InEffectHint limits={typed} effective={effective} field="mcp_logs_max_bytes" />
                                    </>
                                )}
                            </FormField>
                        </div>
                    </Group>
                    <Group title="Live log streams" note={STREAMS_NOTE}>
                        <div className={styles.fields}>
                            {countRow('maxStreams', 'max_streams', STREAM_LABELS.max_streams, {
                                hint: STREAM_HINTS.max_streams + kind + '.',
                            })}
                            {countRow('maxStreamsPerUser', 'max_streams_per_user', STREAM_LABELS.max_streams_per_user, {
                                hint: STREAM_HINTS.max_streams_per_user,
                            })}
                            {countRow(
                                'maxStreamKiBPerMinute',
                                'max_stream_bytes_per_minute',
                                STREAM_LABELS.max_stream_bytes_per_minute,
                                {
                                    unit: 'KiB per minute',
                                    hint: STREAM_HINTS.max_stream_bytes_per_minute,
                                    decimal: true,
                                },
                            )}
                            {countRow('maxStreamTargets', 'max_stream_targets', STREAM_LABELS.max_stream_targets, {
                                unit: 'containers',
                                hint: STREAM_HINTS.max_stream_targets,
                            })}
                        </div>
                    </Group>
                </div>
            </Section>
        </form>
    )
}

function InUseNow({ kind, slug }: { kind: GuardrailResourceKind; slug: string }) {
    const fetch = useCallback(
        (params: ListParams, signal: AbortSignal) => listGuardrailUsage({ ...params, kind, name: slug }, signal),
        [kind, slug],
    )
    const list = useServerList({
        table: 'guardrail-usage-entity',
        fetch,
        defaultSort: '',
        sortKeys: [],
        inUrl: false,
    })
    return (
        <>
            <div className={styles.usageHeader}>
                <Text variant="subheader-2" as="h2">
                    In use now
                </Text>
                <Button view="flat" onClick={list.reload} qa="guardrails-usage-refresh">
                    <Button.Icon>
                        <ArrowsRotateRight />
                    </Button.Icon>
                    Refresh
                </Button>
            </div>
            <UsageTable list={list} showResource={false} qa="guardrails-usage-entity" />
        </>
    )
}
