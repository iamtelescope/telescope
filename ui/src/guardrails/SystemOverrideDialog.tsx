import { useState } from 'react'
import { Dialog, Flex, NumberInput, SegmentedRadioGroup, Select, Text } from '@gravity-ui/uikit'

import {
    createSystemOverride,
    updateSystemOverride,
    type GuardrailSubjectKind,
    type SystemLimits,
    type SystemOverride,
} from '@/api/guardrails'
import { listSimpleUsers } from '@/api/rbac'
import { useResponseToast } from '@/app/useResponseToast'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'
import { unmanageSystemOverride } from '@/api/unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { FormField } from '@/components/form/FormField'
import { SubjectLabel } from '@/components/rbac/SubjectLabel'
import { optionText } from '@/components/form/optionText'
import { DurationInput } from './DurationInput'
import { rateText } from './limitsMath'
import type { OverrideMode } from './overrideForm'
import {
    bodyFromSystemDraft,
    draftFromSystemOverride,
    SYSTEM_FIELDS,
    SYSTEM_LABELS,
    type SystemKey,
    type SystemOverrideDraft,
    type SystemRateOverrideDraft,
} from './systemForm'
import styles from './OverrideDialog.module.css'

interface SystemOverrideDialogProps {
    /** The limits for everyone: what "as for everyone" means, and where "own" starts. */
    base: SystemLimits
    /** Null adds an override; set, it edits that one. */
    editing: SystemOverride | null
    /** Adds the override for this subject: the dialog does not ask who. */
    subject?: SystemOverride['subject']
    /** The override lost the label of the tool that managed it; the dialog stays open. */
    onUnmanaged: (override: SystemOverride) => void
    onClose: () => void
    onSaved: () => void
}

const SUBJECT_KINDS: { value: GuardrailSubjectKind; content: string }[] = [
    { value: 'user', content: 'User' },
    { value: 'service_account', content: 'Service account' },
]

const DRAFT_KEYS: Record<SystemKey, 'api' | 'mcp'> = { api_rate_per_user: 'api', mcp_rate_per_user: 'mcp' }

/**
 * Adds or edits one subject's system override. Each of the two rates is as
 * for everyone, the subject's own, or no limit.
 */
export function SystemOverrideDialog({
    base,
    editing,
    subject,
    onUnmanaged,
    onClose,
    onSaved,
}: SystemOverrideDialogProps) {
    const toast = useResponseToast()
    const [draft, setDraft] = useState<SystemOverrideDraft>(() => ({
        ...draftFromSystemOverride(editing, base),
        ...(subject ? { subject: subject.name } : {}),
    }))
    const [subjectKind, setSubjectKind] = useState<GuardrailSubjectKind>(subject?.kind ?? 'user')
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)
    const known = editing?.subject ?? subject ?? null

    const search = useRemoteSearch(
        async (q, offset, signal) => {
            const r = await listSimpleUsers({ q, offset, limit: REMOTE_SEARCH_LIMIT, kind: subjectKind }, signal)
            return r.result && r.data
                ? { items: r.data.items.map((u) => ({ name: u.username })), total: r.data.total }
                : null
        },
        [subjectKind],
        (option) => option.name,
        known === null,
    )

    const patch = (next: Partial<SystemOverrideDraft>) => setDraft((d) => ({ ...d, ...next }))

    const save = async () => {
        setErrors({})
        setSaving(true)
        const body = bodyFromSystemDraft(draft)
        const response = editing
            ? await updateSystemOverride(editing.subject, { ...body, subject: undefined })
            : await createSystemOverride({ ...body, subject_kind: subjectKind })
        setSaving(false)
        if (response.result && !response.validation.result) {
            setErrors(response.validation.fields)
            toast(response, ['subject', ...SYSTEM_FIELDS])
            return
        }
        if (!response.result) {
            toast(response)
            return
        }
        onSaved()
    }

    const row = (key: SystemKey) => {
        const field = DRAFT_KEYS[key]
        const r: SystemRateOverrideDraft = draft[field]
        const error = errors[`${key}.requests`] ?? errors[`${key}.period`] ?? errors[key]
        const modes: { value: OverrideMode; content: string }[] = [
            { value: 'inherit', content: `As for everyone (${rateText(base[key])})` },
            { value: 'own', content: 'Own' },
            { value: 'none', content: 'No limit' },
        ]
        return (
            <FormField key={key} label={SYSTEM_LABELS[key]} error={error} qa={`system-override-${key}`}>
                {() => (
                    <Flex direction="column" gap="spacing-2">
                        <SegmentedRadioGroup<OverrideMode>
                            value={r.mode}
                            onUpdate={(mode) => patch({ [field]: { ...r, mode } })}
                            options={modes}
                            qa={`system-override-${key}-mode`}
                        />
                        {r.mode === 'own' && (
                            <Flex gap="spacing-3" alignItems="center" wrap>
                                <NumberInput
                                    className={styles.number}
                                    value={r.requests}
                                    onUpdate={(requests) => patch({ [field]: { ...r, requests } })}
                                    min={1}
                                    validationState={errors[`${key}.requests`] ? 'invalid' : undefined}
                                    qa={`system-override-${key}-requests`}
                                />
                                <Text color="secondary">per</Text>
                                <DurationInput
                                    valueMs={r.periodMs}
                                    onChange={(periodMs) => patch({ [field]: { ...r, periodMs } })}
                                    invalid={Boolean(errors[`${key}.period`])}
                                    qa={`system-override-${key}-period`}
                                />
                            </Flex>
                        )}
                    </Flex>
                )}
            </FormField>
        )
    }

    return (
        <Dialog open onOpenChange={(next) => !next && onClose()} maxWidth="m" fullWidth qa="system-override-dialog">
            <Dialog.Header caption={known ? `System override for ${known.name}` : 'Add a system override'} />
            <Dialog.Body>
                <Flex direction="column" gap="spacing-4" className={styles.body}>
                    <ManagedAlert
                        manager={editing?.manager}
                        what="override"
                        unmanage={
                            editing
                                ? {
                                      call: () => unmanageSystemOverride(editing.subject),
                                      done: () => onUnmanaged({ ...editing, manager: undefined }),
                                  }
                                : undefined
                        }
                    />
                    {known ? (
                        <SubjectLabel name={known.name} />
                    ) : (
                        <FormField label="Who" error={errors.subject} required qa="system-override-subject">
                            {(id) => (
                                <Flex gap="spacing-2" wrap>
                                    <SegmentedRadioGroup<GuardrailSubjectKind>
                                        value={subjectKind}
                                        onUpdate={(next) => {
                                            setSubjectKind(next)
                                            patch({ subject: '' })
                                        }}
                                        options={SUBJECT_KINDS}
                                        qa="system-override-subject-kind"
                                    />
                                    <Select
                                        id={id}
                                        qa="system-override-subject-select"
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
                    {known && errors.subject && <Text color="danger">{errors.subject}</Text>}
                    {row('api_rate_per_user')}
                    {row('mcp_rate_per_user')}
                    <Text variant="body-1" color="secondary">
                        A change starts the allowance of this person or service account afresh.
                    </Text>
                </Flex>
            </Dialog.Body>
            <Dialog.Footer
                loading={saving}
                textButtonApply={editing ? 'Save' : 'Add override'}
                textButtonCancel="Cancel"
                onClickButtonApply={() => void save()}
                onClickButtonCancel={onClose}
                propsButtonApply={{ qa: 'system-override-save', disabled: !known && !draft.subject }}
                propsButtonCancel={{ qa: 'system-override-cancel' }}
            />
        </Dialog>
    )
}
