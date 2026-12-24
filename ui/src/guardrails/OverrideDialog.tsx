import { useState, type ReactNode } from 'react'
import { Checkbox, Dialog, Flex, NumberInput, SegmentedRadioGroup, Select, Text } from '@gravity-ui/uikit'

import {
    createOverride,
    updateOverride,
    type GuardrailOverride,
    type GuardrailResourceKind,
    type GuardrailSubjectKind,
    type Limits,
} from '@/api/guardrails'
import { listSimpleUsers } from '@/api/rbac'
import { useAppConfig } from '@/app/BootstrapProvider'
import { useResponseToast } from '@/app/useResponseToast'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { unmanageOverride } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { FormField } from '@/components/form/FormField'
import { SubjectLabel } from '@/components/rbac/SubjectLabel'
import { optionText } from '@/components/form/optionText'
import { DurationInput } from './DurationInput'
import { limitText, mcpLogText, type LimitKey, type McpLogKey } from './limitsMath'
import { bodyFromDraft, draftFromOverride, type OverrideDraft, type OverrideMode } from './overrideForm'
import styles from './OverrideDialog.module.css'

interface OverrideDialogProps {
    kind: GuardrailResourceKind
    slug: string
    /** The resource's own limits: what "as on" means, and where "own" starts. */
    base: Limits
    /** Null adds an override; set, it edits that one. */
    editing: GuardrailOverride | null
    /** The override lost the label of the tool that managed it; the dialog stays open. */
    onUnmanaged: (override: GuardrailOverride) => void
    onClose: () => void
    onSaved: () => void
}

/** The server fields whose errors the form shows on a control. */
const SHOWN_FIELDS = [
    'max_concurrent_per_user',
    'rate_per_user.requests',
    'rate_per_user.period',
    'timeout',
    'max_time_range',
    'mcp_logs_max_rows',
    'mcp_logs_max_bytes',
    'max_streams_per_user',
    'max_stream_bytes_per_minute',
    'max_stream_targets',
]

const SUBJECT_KINDS: { value: GuardrailSubjectKind; content: string }[] = [
    { value: 'user', content: 'User' },
    { value: 'service_account', content: 'Service account' },
]

/**
 * Adds or edits one subject's override. Each limit is as on the resource, the
 * subject's own, or no limit; the timeout has no "no limit".
 */
export function OverrideDialog({ kind, slug, base, editing, onUnmanaged, onClose, onSaved }: OverrideDialogProps) {
    const toast = useResponseToast()
    const serverMax = useAppConfig().mcp_logs
    const [draft, setDraft] = useState<OverrideDraft>(() => draftFromOverride(editing, base))
    const [subjectKind, setSubjectKind] = useState<GuardrailSubjectKind>('user')
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)

    const search = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listSimpleUsers({ q, offset, limit: REMOTE_SEARCH_LIMIT, kind: subjectKind }, signal)
            return r.result && r.data
                ? { items: r.data.items.map((u) => ({ name: u.username })), total: r.data.total }
                : null
        },
        [subjectKind],
        (option) => option.name,
        editing === null,
    )

    const patch = (next: Partial<OverrideDraft>) => setDraft((d) => ({ ...d, ...next }))

    const save = async () => {
        setErrors({})
        setSaving(true)
        const body = bodyFromDraft(draft)
        const response = editing
            ? await updateOverride(kind, slug, editing.subject, { ...body, subject: undefined })
            : await createOverride(kind, slug, { ...body, subject_kind: subjectKind })
        setSaving(false)
        if (response.result && !response.validation.result) {
            setErrors(response.validation.fields)
            toast(response, editing ? SHOWN_FIELDS : ['subject', ...SHOWN_FIELDS])
            return
        }
        if (!response.result) {
            toast(response)
            return
        }
        onSaved()
    }

    const asOn = (key: LimitKey | McpLogKey) => {
        if (key === 'mcp_logs_max_rows') {
            return `As on ${kind} (${mcpLogText(key, base[key], serverMax.max_rows)})`
        }
        if (key === 'mcp_logs_max_bytes') {
            return `As on ${kind} (${mcpLogText(key, base[key], serverMax.max_bytes)})`
        }
        return `As on ${kind} (${limitText(base, key)})`
    }
    const modes = (key: LimitKey | McpLogKey, withNone = true) =>
        [
            { value: 'inherit', content: asOn(key) },
            { value: 'own', content: 'Own' },
            ...(withNone ? [{ value: 'none', content: 'No limit' }] : []),
        ] as { value: OverrideMode; content: string }[]

    const row = (
        key: LimitKey | McpLogKey,
        label: string,
        mode: OverrideMode,
        onMode: (m: OverrideMode) => void,
        own: ReactNode,
        error?: string,
        withNone = true,
    ) => (
        <FormField label={label} error={error} qa={`override-${key}`}>
            {() => (
                <Flex direction="column" gap="spacing-2">
                    <SegmentedRadioGroup<OverrideMode>
                        value={mode}
                        onUpdate={onMode}
                        options={modes(key, withNone)}
                        qa={`override-${key}-mode`}
                    />
                    {mode === 'own' && own}
                </Flex>
            )}
        </FormField>
    )

    const c = draft.maxConcurrentPerUser
    const r = draft.ratePerUser
    const mcpRows = draft.mcpLogsMaxRows
    const mcpKiB = draft.mcpLogsMaxKiB
    const streams = draft.maxStreamsPerUser
    const streamKiB = draft.maxStreamKiBPerMinute
    const targets = draft.maxStreamTargets

    return (
        <Dialog open onOpenChange={(next) => !next && onClose()} maxWidth="m" fullWidth qa="override-dialog">
            <Dialog.Header caption={editing ? `Override for ${editing.subject.name}` : 'Add an override'} />
            <Dialog.Body>
                <Flex direction="column" gap="spacing-4" className={styles.body}>
                    <ManagedAlert
                        manager={editing?.manager}
                        what="override"
                        unmanage={
                            editing
                                ? {
                                      call: () => unmanageOverride(kind, slug, editing.subject),
                                      done: () => onUnmanaged({ ...editing, manager: undefined }),
                                  }
                                : undefined
                        }
                    />
                    {editing ? (
                        <SubjectLabel name={editing.subject.name} />
                    ) : (
                        <FormField label="Who" error={errors.subject} required qa="override-subject">
                            {(id) => (
                                <Flex gap="spacing-2" wrap>
                                    <SegmentedRadioGroup<GuardrailSubjectKind>
                                        value={subjectKind}
                                        onUpdate={(next) => {
                                            setSubjectKind(next)
                                            patch({ subject: '' })
                                        }}
                                        options={SUBJECT_KINDS}
                                        qa="override-subject-kind"
                                    />
                                    <Select
                                        id={id}
                                        qa="override-subject-select"
                                        value={draft.subject ? [draft.subject] : []}
                                        onUpdate={(next) => patch({ subject: next[0] ?? '' })}
                                        getOptionText={optionText}
                                        options={search.withMore(
                                            search.items.map((option) => ({
                                                value: option.name,
                                                text: option.name,
                                                content: <SubjectLabel name={option.name} />,
                                            })),
                                        )}
                                        placeholder={
                                            subjectKind === 'user' ? 'Select a user…' : 'Select a service account…'
                                        }
                                        {...search.selectProps}
                                        renderOption={renderWithLoadMore(search)}
                                        width={240}
                                        validationState={errors.subject ? 'invalid' : undefined}
                                    />
                                </Flex>
                            )}
                        </FormField>
                    )}

                    {row(
                        'max_concurrent_per_user',
                        'Concurrent queries',
                        c.mode,
                        (mode) => patch({ maxConcurrentPerUser: { ...c, mode } }),
                        <NumberInput
                            className={styles.number}
                            value={c.value}
                            onUpdate={(value) => patch({ maxConcurrentPerUser: { ...c, value } })}
                            min={1}
                            validationState={errors.max_concurrent_per_user ? 'invalid' : undefined}
                            qa="override-max_concurrent_per_user-value"
                        />,
                        errors.max_concurrent_per_user,
                    )}

                    {row(
                        'rate_per_user',
                        'Queries per period',
                        r.mode,
                        (mode) => patch({ ratePerUser: { ...r, mode } }),
                        <Flex gap="spacing-3" alignItems="center" wrap>
                            <NumberInput
                                className={styles.number}
                                value={r.requests}
                                onUpdate={(requests) => patch({ ratePerUser: { ...r, requests } })}
                                min={1}
                                validationState={errors['rate_per_user.requests'] ? 'invalid' : undefined}
                                qa="override-rate_per_user-requests"
                            />
                            <Text color="secondary">per</Text>
                            <DurationInput
                                valueMs={r.periodMs}
                                onChange={(periodMs) => patch({ ratePerUser: { ...r, periodMs } })}
                                invalid={Boolean(errors['rate_per_user.period'])}
                                qa="override-rate_per_user-period"
                            />
                        </Flex>,
                        errors['rate_per_user.requests'] ?? errors['rate_per_user.period'],
                    )}

                    {row(
                        'timeout',
                        'Query timeout',
                        draft.timeout.mode,
                        (mode) => patch({ timeout: { ...draft.timeout, mode: mode === 'own' ? 'own' : 'inherit' } }),
                        <DurationInput
                            valueMs={draft.timeout.ms}
                            onChange={(ms) => patch({ timeout: { ...draft.timeout, ms } })}
                            invalid={Boolean(errors.timeout)}
                            qa="override-timeout-value"
                        />,
                        errors.timeout,
                        false,
                    )}

                    {row(
                        'max_time_range',
                        'Longest time range',
                        draft.maxTimeRange.mode,
                        (mode) => patch({ maxTimeRange: { ...draft.maxTimeRange, mode } }),
                        <DurationInput
                            valueMs={draft.maxTimeRange.ms}
                            onChange={(ms) => patch({ maxTimeRange: { ...draft.maxTimeRange, ms } })}
                            invalid={Boolean(errors.max_time_range)}
                            qa="override-max_time_range-value"
                        />,
                        errors.max_time_range,
                    )}

                    {row(
                        'mcp_logs_max_rows',
                        'MCP: most rows',
                        mcpRows.mode,
                        (mode) => patch({ mcpLogsMaxRows: { ...mcpRows, mode: mode === 'own' ? 'own' : 'inherit' } }),
                        <Flex gap="spacing-3" alignItems="center">
                            <NumberInput
                                className={styles.number}
                                value={mcpRows.value}
                                onUpdate={(value) => patch({ mcpLogsMaxRows: { ...mcpRows, value } })}
                                min={1}
                                validationState={errors.mcp_logs_max_rows ? 'invalid' : undefined}
                                qa="override-mcp_logs_max_rows-value"
                            />
                            <Text color="secondary">rows</Text>
                        </Flex>,
                        errors.mcp_logs_max_rows,
                        false,
                    )}

                    {row(
                        'mcp_logs_max_bytes',
                        'MCP: largest answer',
                        mcpKiB.mode,
                        (mode) => patch({ mcpLogsMaxKiB: { ...mcpKiB, mode: mode === 'own' ? 'own' : 'inherit' } }),
                        <Flex gap="spacing-3" alignItems="center">
                            <NumberInput
                                className={styles.number}
                                value={mcpKiB.value}
                                onUpdate={(value) => patch({ mcpLogsMaxKiB: { ...mcpKiB, value } })}
                                min={1}
                                allowDecimal
                                validationState={errors.mcp_logs_max_bytes ? 'invalid' : undefined}
                                qa="override-mcp_logs_max_bytes-value"
                            />
                            <Text color="secondary">KiB</Text>
                        </Flex>,
                        errors.mcp_logs_max_bytes,
                        false,
                    )}

                    {row(
                        'max_streams_per_user',
                        'Open live streams',
                        streams.mode,
                        (mode) => patch({ maxStreamsPerUser: { ...streams, mode } }),
                        <NumberInput
                            className={styles.number}
                            value={streams.value}
                            onUpdate={(value) => patch({ maxStreamsPerUser: { ...streams, value } })}
                            min={1}
                            validationState={errors.max_streams_per_user ? 'invalid' : undefined}
                            qa="override-max_streams_per_user-value"
                        />,
                        errors.max_streams_per_user,
                    )}

                    {row(
                        'max_stream_bytes_per_minute',
                        'Data per stream',
                        streamKiB.mode,
                        (mode) => patch({ maxStreamKiBPerMinute: { ...streamKiB, mode } }),
                        <Flex gap="spacing-3" alignItems="center">
                            <NumberInput
                                className={styles.number}
                                value={streamKiB.value}
                                onUpdate={(value) => patch({ maxStreamKiBPerMinute: { ...streamKiB, value } })}
                                min={1}
                                allowDecimal
                                validationState={errors.max_stream_bytes_per_minute ? 'invalid' : undefined}
                                qa="override-max_stream_bytes_per_minute-value"
                            />
                            <Text color="secondary">KiB per minute</Text>
                        </Flex>,
                        errors.max_stream_bytes_per_minute,
                    )}

                    {row(
                        'max_stream_targets',
                        'Containers per stream',
                        targets.mode,
                        (mode) => patch({ maxStreamTargets: { ...targets, mode } }),
                        <Flex gap="spacing-3" alignItems="center">
                            <NumberInput
                                className={styles.number}
                                value={targets.value}
                                onUpdate={(value) => patch({ maxStreamTargets: { ...targets, value } })}
                                min={1}
                                validationState={errors.max_stream_targets ? 'invalid' : undefined}
                                qa="override-max_stream_targets-value"
                            />
                            <Text color="secondary">containers</Text>
                        </Flex>,
                        errors.max_stream_targets,
                    )}

                    <Flex direction="column" gap="spacing-1">
                        <Checkbox
                            checked={draft.bypassShared}
                            onUpdate={(bypassShared) => patch({ bypassShared })}
                            qa="override-bypass_shared"
                        >
                            Not stopped by the limits on everyone
                        </Checkbox>
                        <Text variant="body-1" color="secondary">
                            Their queries and streams still count against those limits, but are never refused by them: a
                            way in for an administrator when the {kind} is overloaded. Only on this {kind}.
                        </Text>
                    </Flex>
                </Flex>
            </Dialog.Body>
            <Dialog.Footer
                loading={saving}
                textButtonApply={editing ? 'Save' : 'Add override'}
                textButtonCancel="Cancel"
                onClickButtonApply={() => void save()}
                onClickButtonCancel={onClose}
                propsButtonApply={{ qa: 'override-save', disabled: !editing && !draft.subject }}
                propsButtonCancel={{ qa: 'override-cancel' }}
            />
        </Dialog>
    )
}
