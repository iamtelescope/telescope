import { useCallback, useMemo, useState, type FormEvent, type MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import {
    Alert,
    Button,
    DefinitionList,
    Flex,
    Icon,
    Label,
    Link,
    NumberInput,
    Skeleton,
    Switch,
    Text,
    TextInput,
} from '@gravity-ui/uikit'
import { Check, Magnifier, Pencil, Plus, TrashBin } from '@gravity-ui/icons'
import { DataTable, type DataTableColumn } from '@/components/table/DataTable'

import {
    deleteSystemOverride,
    getSystemGuardrails,
    getSystemOverride,
    listSystemOverrides,
    updateSystemGuardrails,
    type GuardrailSubjectKind,
    type SystemLimits,
    type SystemOverride,
} from '@/api/guardrails'
import type { ListParams } from '@/api/listing'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useNotify, useResponseToast } from '@/app/useResponseToast'
import { useServerList } from '@/app/useServerList'
import { ConfirmDialog } from '@/components/common/ConfirmDialog'
import { EmptyState, emptyReason } from '@/components/common/EmptyState'
import { unmanageSystemGuardrails, unmanageSystemOverride } from '@/api/unmanage'
import type { Unmanage } from '@/components/common/Unmanage'
import { ManagedAlert } from '@/components/common/ManagedAlert'
import { MANAGED_COLUMN, managedColumn } from '@/components/common/ManagedLabel'
import { SubmitButton } from '@/components/common/SubmitButton'
import { TablePagination } from '@/components/common/TablePagination'
import { TableSkeleton } from '@/components/common/TableSkeleton'
import { FormField } from '@/components/form/FormField'
import { usePageLoading } from '@/components/layout/Page'
import { Section } from '@/components/layout/Section'
import columnStyles from '@/components/common/tableColumns.module.css'
import { DurationInput } from './DurationInput'
import type { RateDraft } from './limitsForm'
import { rateText } from './limitsMath'
import { SystemOverrideDialog } from './SystemOverrideDialog'
import {
    draftFromSystem,
    SYSTEM_FIELDS,
    SYSTEM_KEYS,
    SYSTEM_LABELS,
    systemFromDraft,
    systemOverrideText,
    type SystemDraft,
    type SystemKey,
} from './systemForm'
import panel from './GuardrailsPanel.module.css'
import tableStyles from './OverridesTable.module.css'

const RATE_TITLE = 'Rate limits'
const RATE_NOTE =
    'Calls to Telescope itself, per person or service account. The whole allowance can be spent at once; it comes back evenly over the period.'
const OVERRIDES_TITLE = 'Overrides'
const OVERRIDES_NOTE = 'A person or service account with its own system limits.'
const API_WARNING =
    'This limit also applies to this web interface, and to you. One page makes many requests: a low value locks everyone out, this page included.'

const OVERRIDE_COLUMNS = [
    { id: 'subject', name: 'Who' },
    ...SYSTEM_KEYS.map((key) => ({
        id: key,
        name: SYSTEM_LABELS[key],
        className: columnStyles.shrink,
        meta: { shrink: true },
    })),
    MANAGED_COLUMN,
]

/** Both cards before their data: the real headings, labels and column headings. */
export function SystemGuardrailsSkeleton() {
    return (
        <div className={panel.columns}>
            <Section title={RATE_TITLE} note={RATE_NOTE}>
                <DefinitionList responsive>
                    {SYSTEM_KEYS.map((key) => (
                        <DefinitionList.Item key={key} name={SYSTEM_LABELS[key]}>
                            <Skeleton className={panel.skeletonRow} />
                        </DefinitionList.Item>
                    ))}
                </DefinitionList>
            </Section>
            <Section title={OVERRIDES_TITLE} note={OVERRIDES_NOTE} flush>
                <TableSkeleton columns={OVERRIDE_COLUMNS} rows={3} />
            </Section>
        </div>
    )
}

/**
 * The system guardrails and their overrides, side by side. For those with
 * manage_system_guardrails or view_guardrail_usage; only the first may change
 * them.
 */
export function SystemGuardrails({ canEdit }: { canEdit: boolean }) {
    const toast = useResponseToast()
    const [limits, setLimits] = useState<SystemLimits | null>(null)
    const [failed, setFailed] = useState(false)
    const [editing, setEditing] = useState(false)
    usePageLoading(!limits && !failed)

    useAbortableEffect((signal) => {
        void (async () => {
            const response = await getSystemGuardrails(signal)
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
    }, [])

    if (failed) {
        return (
            <Text variant="body-1" color="secondary">
                The system guardrails could not be loaded.
            </Text>
        )
    }
    if (!limits) {
        return <SystemGuardrailsSkeleton />
    }

    const unmanage: Unmanage = {
        call: unmanageSystemGuardrails,
        done: () => setLimits({ ...limits, manager: undefined }),
    }

    return (
        <div className={panel.columns}>
            {editing ? (
                <SystemForm
                    limits={limits}
                    unmanage={unmanage}
                    onCancel={() => setEditing(false)}
                    onSaved={(saved) => {
                        setLimits(saved)
                        setEditing(false)
                    }}
                />
            ) : (
                <Section
                    title={RATE_TITLE}
                    note={RATE_NOTE}
                    qa="system-guardrails-summary"
                    actions={
                        canEdit && (
                            <Button view="outlined" onClick={() => setEditing(true)} qa="system-guardrails-edit">
                                <Button.Icon>
                                    <Pencil />
                                </Button.Icon>
                                Edit
                            </Button>
                        )
                    }
                >
                    <ManagedAlert
                        manager={limits.manager}
                        what="set of guardrails"
                        unmanage={canEdit ? unmanage : undefined}
                    />
                    <DefinitionList responsive>
                        {SYSTEM_KEYS.map((key) => (
                            <DefinitionList.Item key={key} name={SYSTEM_LABELS[key]}>
                                <Text variant="body-1" qa={`system-guardrails-value-${key}`}>
                                    {rateText(limits[key])}
                                </Text>
                            </DefinitionList.Item>
                        ))}
                    </DefinitionList>
                </Section>
            )}
            <SystemOverrides base={limits} canEdit={canEdit} />
        </div>
    )
}

interface SystemFormProps {
    limits: SystemLimits
    unmanage: Unmanage
    onCancel: () => void
    onSaved: (limits: SystemLimits) => void
}

function SystemForm({ limits, unmanage, onCancel, onSaved }: SystemFormProps) {
    const toast = useResponseToast()
    const notify = useNotify()
    const [draft, setDraft] = useState<SystemDraft>(() => draftFromSystem(limits))
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)
    usePageLoading(saving)

    const save = async (event: FormEvent) => {
        event.preventDefault()
        setErrors({})
        setSaving(true)
        const response = await updateSystemGuardrails(systemFromDraft(draft))
        setSaving(false)
        if (response.result && !response.validation.result) {
            setErrors(response.validation.fields)
            toast(response, SYSTEM_FIELDS)
            return
        }
        if (!response.result || !response.data) {
            toast(response)
            return
        }
        notify('System guardrails saved')
        onSaved(response.data)
    }

    const rateRow = (field: 'api' | 'mcp', key: SystemKey) => {
        const r: RateDraft = draft[field]
        const set = (next: RateDraft) => setDraft((d) => ({ ...d, [field]: next }))
        const err = errors[`${key}.requests`] ?? errors[`${key}.period`] ?? errors[key]
        return (
            <FormField label={SYSTEM_LABELS[key]} error={err} qa={`system-guardrails-${key}`}>
                {(id) => (
                    <div className={panel.row}>
                        <NumberInput
                            id={id}
                            className={panel.number}
                            value={r.on ? r.requests : null}
                            onUpdate={(requests) => set({ ...r, requests })}
                            min={1}
                            disabled={!r.on}
                            validationState={errors[`${key}.requests`] ? 'invalid' : undefined}
                        />
                        <Text color="secondary">per</Text>
                        <DurationInput
                            valueMs={r.periodMs}
                            onChange={(periodMs) => set({ ...r, periodMs })}
                            disabled={!r.on}
                            invalid={Boolean(errors[`${key}.period`])}
                            qa={`system-guardrails-${key}-period`}
                        />
                        <Switch
                            checked={!r.on}
                            onUpdate={(noLimit) => set({ ...r, on: !noLimit })}
                            content="No limit"
                        />
                    </div>
                )}
            </FormField>
        )
    }

    return (
        <form onSubmit={save} data-qa="system-guardrails-form">
            <Section
                title={RATE_TITLE}
                note={RATE_NOTE}
                actions={
                    <>
                        <Button view="flat" onClick={onCancel} disabled={saving} qa="system-guardrails-cancel">
                            Cancel
                        </Button>
                        <SubmitButton
                            view="action"
                            type="submit"
                            loading={saving}
                            icon={<Check />}
                            qa="system-guardrails-save"
                        >
                            Save
                        </SubmitButton>
                    </>
                }
            >
                <ManagedAlert manager={limits.manager} what="set of guardrails" unmanage={unmanage} />
                <div className={panel.groups}>
                    {rateRow('api', 'api_rate_per_user')}
                    {draft.api.on && <Alert theme="warning" message={API_WARNING} qa="system-guardrails-api-warning" />}
                    {rateRow('mcp', 'mcp_rate_per_user')}
                </div>
            </Section>
        </form>
    )
}

function subjectHref(subject: SystemOverride['subject']): string {
    return subject.kind === 'service_account'
        ? `/service-accounts/${subject.name}?tab=guardrails`
        : `/rbac/users/${subject.name}?tab=guardrails`
}

function SystemOverrides({ base, canEdit }: { base: SystemLimits; canEdit: boolean }) {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const notify = useNotify()
    const [dialog, setDialog] = useState<{ editing: SystemOverride | null } | null>(null)
    const [removing, setRemoving] = useState<SystemOverride | null>(null)
    const [busy, setBusy] = useState(false)

    const fetch = useCallback((params: ListParams, signal: AbortSignal) => listSystemOverrides(params, signal), [])
    const list = useServerList({
        table: 'system-guardrail-overrides',
        fetch,
        defaultSort: '',
        sortKeys: [],
        inUrl: false,
    })

    const columns = useMemo<DataTableColumn<SystemOverride>[]>(
        () => [
            {
                id: 'subject',
                name: 'Who',
                template: (o) => {
                    const href = subjectHref(o.subject)
                    return (
                        <Flex gap="spacing-1" alignItems="center" wrap>
                            <Link
                                href={href}
                                onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                                    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                                        return
                                    }
                                    event.preventDefault()
                                    navigate(href)
                                }}
                                qa={`system-override-row-${o.subject.name}`}
                            >
                                {o.subject.name}
                            </Link>
                            {o.subject.kind === 'service_account' && <Label size="xs">service account</Label>}
                        </Flex>
                    )
                },
            },
            ...SYSTEM_KEYS.map(
                (key): DataTableColumn<SystemOverride> => ({
                    id: key,
                    name: SYSTEM_LABELS[key],
                    className: columnStyles.shrink,
                    meta: { shrink: true },
                    template: (o) => systemOverrideText(o, key) ?? <Text color="hint">as for everyone</Text>,
                }),
            ),
            managedColumn((o) => o.manager),
            ...(canEdit
                ? [
                      {
                          id: 'actions',
                          name: '',
                          className: columnStyles.shrink,
                          meta: { shrink: true },
                          template: (o: SystemOverride) => (
                              <Flex gap="spacing-1">
                                  <Button
                                      view="flat"
                                      size="s"
                                      onClick={() => setDialog({ editing: o })}
                                      qa={`system-override-edit-${o.subject.name}`}
                                      title="Edit"
                                  >
                                      <Button.Icon>
                                          <Pencil />
                                      </Button.Icon>
                                  </Button>
                                  <Button
                                      view="flat"
                                      size="s"
                                      onClick={() => setRemoving(o)}
                                      qa={`system-override-delete-${o.subject.name}`}
                                      title="Remove"
                                  >
                                      <Button.Icon>
                                          <TrashBin />
                                      </Button.Icon>
                                  </Button>
                              </Flex>
                          ),
                      } satisfies DataTableColumn<SystemOverride>,
                  ]
                : []),
        ],
        [navigate, canEdit],
    )

    const remove = async () => {
        if (!removing) {
            return
        }
        setBusy(true)
        const response = await deleteSystemOverride(removing.subject)
        setBusy(false)
        if (!response.result) {
            toast(response)
            return
        }
        setRemoving(null)
        notify('Override removed')
        list.reload()
    }

    const actions = canEdit && (
        <Button view="outlined" onClick={() => setDialog({ editing: null })} qa="system-override-add">
            <Button.Icon>
                <Plus />
            </Button.Icon>
            Add override
        </Button>
    )

    return (
        <>
            <Section title={OVERRIDES_TITLE} note={OVERRIDES_NOTE} actions={actions} flush qa="system-overrides">
                {list.loading ? (
                    <TableSkeleton columns={OVERRIDE_COLUMNS} rows={3} />
                ) : (
                    <>
                        {(list.total > 0 || list.search) && (
                            <div className={tableStyles.filter}>
                                <TextInput
                                    qa="system-overrides-filter"
                                    value={list.search}
                                    onUpdate={list.setSearch}
                                    placeholder="Filter by who…"
                                    size="s"
                                    hasClear
                                    startContent={
                                        <Icon data={Magnifier} size={14} className={tableStyles.filterIcon} />
                                    }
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
                                          : 'No overrides'
                                }
                            />
                        ) : (
                            <DataTable
                                data={list.items}
                                columns={columns}
                                getRowId={(o) => `${o.subject.kind}:${o.subject.name}`}
                            />
                        )}
                        <TablePagination
                            qa="system-overrides"
                            page={list.page}
                            pageSize={list.pageSize}
                            pageSizeOptions={list.pageSizeOptions}
                            total={list.total}
                            onPageChange={list.setPage}
                            onPageSizeChange={list.setPageSize}
                        />
                    </>
                )}
            </Section>
            {dialog && (
                <SystemOverrideDialog
                    base={base}
                    editing={dialog.editing}
                    onUnmanaged={(editing) => {
                        setDialog({ editing })
                        list.reload()
                    }}
                    onClose={() => setDialog(null)}
                    onSaved={() => {
                        notify(dialog.editing ? 'Override saved' : 'Override added')
                        setDialog(null)
                        list.reload()
                    }}
                />
            )}
            <ConfirmDialog
                open={removing !== null}
                caption="Remove the system override?"
                confirmText="Remove"
                loading={busy}
                onConfirm={() => void remove()}
                onClose={() => setRemoving(null)}
            >
                {removing?.subject.name} goes back to the limits for everyone.
            </ConfirmDialog>
        </>
    )
}

const SUBJECT_TITLE = 'System guardrails'
const SUBJECT_NOTE = (name: string) => `The limits of ${name} on calls to Telescope itself.`

/** The card before its data: its heading and the two labels. */
export function SubjectSystemOverrideSkeleton({ name }: { name: string }) {
    return (
        <Section title={SUBJECT_TITLE} note={SUBJECT_NOTE(name)}>
            <DefinitionList responsive>
                {SYSTEM_KEYS.map((key) => (
                    <DefinitionList.Item key={key} name={SYSTEM_LABELS[key]}>
                        <Skeleton className={panel.skeletonRow} />
                    </DefinitionList.Item>
                ))}
            </DefinitionList>
        </Section>
    )
}

interface SubjectSystemOverrideProps {
    kind: GuardrailSubjectKind
    name: string
    canEdit: boolean
}

/**
 * One person's or service account's system limits, on its own page: what
 * applies to it, and its override when it has one.
 */
export function SubjectSystemOverride({ kind, name, canEdit }: SubjectSystemOverrideProps) {
    const toast = useResponseToast()
    const notify = useNotify()
    const [base, setBase] = useState<SystemLimits | null>(null)
    const [override, setOverride] = useState<SystemOverride | null>(null)
    const [failed, setFailed] = useState(false)
    const [attempt, setAttempt] = useState(0)
    const [dialog, setDialog] = useState(false)
    const [removing, setRemoving] = useState(false)
    const [busy, setBusy] = useState(false)

    useAbortableEffect(
        (signal) => {
            void (async () => {
                const [limits, own] = await Promise.all([
                    getSystemGuardrails(signal),
                    getSystemOverride({ kind, name }, signal),
                ])
                if (limits.aborted || own.aborted) {
                    return
                }
                if (!limits.result || !limits.data) {
                    setFailed(true)
                    toast(limits)
                    return
                }
                setBase(limits.data)
                // "not found" is the usual answer: most subjects have no override.
                setOverride(own.result && own.data ? own.data : null)
            })()
        },
        [kind, name, attempt],
    )

    if (failed) {
        return (
            <Section title={SUBJECT_TITLE} note={SUBJECT_NOTE(name)}>
                <Text variant="body-1" color="secondary">
                    The system guardrails could not be loaded.
                </Text>
            </Section>
        )
    }
    if (!base) {
        return <SubjectSystemOverrideSkeleton name={name} />
    }

    const remove = async () => {
        setBusy(true)
        const response = await deleteSystemOverride({ kind, name })
        setBusy(false)
        if (!response.result) {
            toast(response)
            return
        }
        setRemoving(false)
        setOverride(null)
        notify('Override removed')
    }

    return (
        <>
            <Section
                title={SUBJECT_TITLE}
                note={SUBJECT_NOTE(name)}
                qa="subject-system-override"
                actions={
                    canEdit && (
                        <>
                            {override && (
                                <Button
                                    view="flat"
                                    onClick={() => setRemoving(true)}
                                    qa="subject-system-override-remove"
                                >
                                    <Button.Icon>
                                        <TrashBin />
                                    </Button.Icon>
                                    Remove override
                                </Button>
                            )}
                            <Button view="outlined" onClick={() => setDialog(true)} qa="subject-system-override-edit">
                                <Button.Icon>{override ? <Pencil /> : <Plus />}</Button.Icon>
                                {override ? 'Edit override' : 'Add override'}
                            </Button>
                        </>
                    )
                }
            >
                <ManagedAlert
                    manager={override?.manager}
                    what="override"
                    unmanage={
                        canEdit && override
                            ? {
                                  call: () => unmanageSystemOverride(override.subject),
                                  done: () => setOverride({ ...override, manager: undefined }),
                              }
                            : undefined
                    }
                />
                <DefinitionList responsive>
                    {SYSTEM_KEYS.map((key) => {
                        const own = override ? systemOverrideText(override, key) : null
                        return (
                            <DefinitionList.Item key={key} name={SYSTEM_LABELS[key]}>
                                <Flex gap="spacing-2" alignItems="center" wrap>
                                    <Text variant="body-1" qa={`subject-system-override-${key}`}>
                                        {own ?? rateText(base[key])}
                                    </Text>
                                    {own ? (
                                        <Label size="xs" theme="info">
                                            override
                                        </Label>
                                    ) : (
                                        <Text color="hint">as for everyone</Text>
                                    )}
                                </Flex>
                            </DefinitionList.Item>
                        )
                    })}
                </DefinitionList>
            </Section>
            {dialog && (
                <SystemOverrideDialog
                    base={base}
                    editing={override}
                    subject={{ kind, name }}
                    onUnmanaged={setOverride}
                    onClose={() => setDialog(false)}
                    onSaved={() => {
                        notify(override ? 'Override saved' : 'Override added')
                        setDialog(false)
                        setAttempt((n) => n + 1)
                    }}
                />
            )}
            <ConfirmDialog
                open={removing}
                caption="Remove the system override?"
                confirmText="Remove"
                loading={busy}
                onConfirm={() => void remove()}
                onClose={() => setRemoving(false)}
            >
                {name} goes back to the limits for everyone.
            </ConfirmDialog>
        </>
    )
}
