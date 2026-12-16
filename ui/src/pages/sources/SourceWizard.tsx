import { useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Card, Flex, Stepper, useToaster } from '@gravity-ui/uikit'
import { Check, ChevronLeft, ChevronRight, Xmark } from '@gravity-ui/icons'

import { createSource, updateSource, type Source } from '@/api/sources'
import { SLUG_HINT, SLUG_PATTERN, slugify } from '@/api/slug'
import { useResponseToast } from '@/app/useResponseToast'
import { SubmitButton } from '@/components/common/SubmitButton'
import { ColumnsStep } from './steps/ColumnsStep'
import { ConnectionStep, type ConnectionChoice } from './steps/ConnectionStep'
import { SettingsStep, unknownChosenColumns } from './steps/SettingsStep'
import { NamingStep } from './steps/NamingStep'
import type { StepErrors } from './steps/types'
import { SourceSummary } from './SourceSummary'
import {
    draftFromSource,
    duplicateColumnNames,
    emptyDraft,
    isAgentKind,
    isTableKind,
    toPayload,
    type SourceDraft,
} from './sourceDraft'
import styles from './SourceWizard.module.css'

type StepId = 'connection' | 'columns' | 'settings' | 'naming' | 'review'

const STEPS: { id: StepId; title: string }[] = [
    { id: 'connection', title: 'Connection' },
    { id: 'columns', title: 'Columns' },
    { id: 'settings', title: 'Settings' },
    { id: 'naming', title: 'Naming' },
    { id: 'review', title: 'Review' },
]

/** Which step owns a given server field, so validation errors land in view. */
const STEP_FOR_FIELD: Record<string, StepId> = {
    connection: 'connection',
    catalog: 'connection',
    database: 'connection',
    table: 'connection',
    settings: 'connection',
    graph_window_seconds: 'connection',
    graph_parallel_queries: 'connection',
    namespace: 'connection',
    namespace_label_selector: 'connection',
    namespace_field_selector: 'connection',
    pod_label_selector: 'connection',
    pod_field_selector: 'connection',
    max_streams: 'connection',
    type: 'connection',
    columns: 'columns',
    time_column: 'settings',
    date_column: 'settings',
    severity_column: 'settings',
    severity_rules: 'settings',
    scope: 'settings',
    order_by: 'settings',
    default_chosen_columns: 'settings',
    execute_query_on_open: 'settings',
    slug: 'naming',
    name: 'naming',
    description: 'naming',
}

function validateConnection(draft: SourceDraft, hidden: boolean): StepErrors {
    const errors: StepErrors = {}
    if (!draft.connectionSlug && !hidden) {
        errors.connection = 'Connection is required'
        return errors
    }
    if (draft.kind === 'starrocks' && !draft.catalog.trim()) {
        errors.catalog = 'Catalog is required for StarRocks'
    }
    if (isTableKind(draft.kind)) {
        if (!draft.database.trim()) {
            errors.database = 'Database is required'
        }
        if (!draft.table.trim()) {
            errors.table = 'Table is required'
        }
    }
    return errors
}

function validateSettings(draft: SourceDraft): StepErrors {
    const errors: StepErrors = {}
    // Docker and Kubernetes pin the time column to `time`, so it is never blank.
    if (!isAgentKind(draft.kind) && draft.sourceType !== 'generic' && !draft.timeColumn.trim()) {
        errors.time_column = 'Time column is required'
    }
    if (!draft.defaultChosenColumns.trim()) {
        errors.default_chosen_columns = 'Default chosen columns is required'
    } else {
        const unknown = unknownChosenColumns(draft)
        if (unknown.length > 0) {
            errors.default_chosen_columns = `No such column: ${unknown.join(', ')}`
        }
    }
    const open = draft.scope.find(
        (f) =>
            !f.column ||
            (f.values === 'source' && (!f.source || !f.source_column)) ||
            (f.values === 'list' && !f.list?.length),
    )
    if (isTableKind(draft.kind) && draft.sourceType === 'logs' && open) {
        errors.scope = `${open.column || 'A new field'}: fill in the required settings`
    }
    return errors
}

function validateNaming(draft: SourceDraft): StepErrors {
    const errors: StepErrors = {}
    if (!draft.name.trim()) {
        errors.name = 'Name is required'
    }
    if (draft.slug && !SLUG_PATTERN.test(draft.slug)) {
        errors.slug = SLUG_HINT
    }
    return errors
}

interface SourceWizardProps {
    /** Present when editing. */
    source?: Source
}

export function SourceWizard({ source }: SourceWizardProps) {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const toaster = useToaster()

    const [step, setStep] = useState<StepId>('connection')
    const [draft, setDraft] = useState<SourceDraft>(() => (source ? draftFromSource(source) : emptyDraft()))
    const [errors, setErrors] = useState<StepErrors>({})
    const [showColumnValidation, setShowColumnValidation] = useState(false)
    // Seeded from the source on edit. The server names the connection only when
    // the caller can read it; an unreadable one stays as it is unless replaced.
    const [connection, setConnection] = useState<ConnectionChoice | null>(() =>
        source?.connection ? { slug: source.connection.slug, name: source.connection.name, kind: source.kind } : null,
    )
    const connectionHidden = Boolean(source) && !source?.connection
    const [saving, setSaving] = useState(false)

    const stepIndex = STEPS.findIndex((s) => s.id === step)
    const editing = Boolean(source)

    // Held here rather than in ColumnsStep: that step unmounts every time you
    // leave it, so a flag inside it would reset and re-add columns you had
    // deliberately deleted.
    const autoloaded = useRef(false)

    const slugTouched = useRef(editing)

    const connectionName =
        connection?.slug === draft.connectionSlug
            ? connection?.name
            : connectionHidden && !draft.connectionSlug
              ? 'Unchanged (you cannot see this connection)'
              : undefined

    const change = (patch: Partial<SourceDraft>) => {
        // A hand-edited slug latches and stops following the name. Editing
        // starts latched: the stored slug is the source's existing address.
        if (patch.slug !== undefined) {
            slugTouched.current = true
        }
        setDraft((current) => {
            // Picking a different connection kind clears the column list, since
            // the old target's schema no longer applies. The autoload marker has
            // to fall with it or the Columns step will never refill -- and for
            // Docker and Kubernetes, whose columns cannot be added by hand, that
            // leaves the step permanently empty.
            if (patch.kind !== undefined && patch.kind !== current.kind) {
                autoloaded.current = false
            }
            const next = { ...current, ...patch }
            if (patch.name !== undefined && !slugTouched.current) {
                next.slug = slugify(patch.name)
            }
            return next
        })
        // Clear only what the edit could plausibly fix, so unrelated messages
        // from a failed save stay put.
        setErrors((current) => {
            const next = { ...current }
            for (const key of Object.keys(patch)) {
                delete next[key]
            }
            return next
        })
    }

    /** Gate on leaving a step, so nothing invalid is carried forward. */
    const goNext = () => {
        if (step === 'connection') {
            const found = validateConnection(draft, connectionHidden)
            setErrors(found)
            if (Object.keys(found).length > 0) {
                return
            }
        }
        if (step === 'columns') {
            const bad = draft.columns.some((c) => !c.name.trim() || !c.type.trim())
            setShowColumnValidation(bad)
            if (bad) {
                return
            }
            if (duplicateColumnNames(draft.columns).length > 0) {
                setShowColumnValidation(true)
                return
            }
        }
        if (step === 'settings') {
            const found = validateSettings(draft)
            setErrors(found)
            if (Object.keys(found).length > 0) {
                return
            }
        }
        if (step === 'naming') {
            const found = validateNaming(draft)
            setErrors(found)
            if (Object.keys(found).length > 0) {
                return
            }
        }
        setErrors({})
        setStep(STEPS[Math.min(stepIndex + 1, STEPS.length - 1)].id)
    }

    const goBack = () => setStep(STEPS[Math.max(stepIndex - 1, 0)].id)

    const cancel = () => navigate(source ? `/sources/${source.slug}` : '/sources')

    const submit = async () => {
        setSaving(true)
        setErrors({})
        const payload = toPayload(draft)
        const response = source ? await updateSource(source.slug, payload) : await createSource(payload)
        setSaving(false)

        // Field errors arrive with result:true; route the user to the step that
        // owns the first offending field rather than leaving them on Review.
        if (response.result && !response.validation.result) {
            const fields = response.validation.fields
            setErrors(fields)
            const owning = Object.keys(fields)
                .map((field) => STEP_FOR_FIELD[field])
                .filter(Boolean)
            if (owning.length > 0) {
                const earliest = STEPS.findIndex((s) => owning.includes(s.id))
                setStep(STEPS[earliest === -1 ? 0 : earliest].id)
            }
            if (response.validation.non_field.length > 0) {
                toast(response)
            }
            return
        }

        toast(response)
        if (response.result) {
            response.data?.warnings?.forEach((warning, index) =>
                toaster.add({
                    name: `source-warning-${Date.now()}-${index}`,
                    title: 'The source is saved, but check this',
                    content: warning,
                    theme: 'warning',
                    autoHiding: false,
                }),
            )
            navigate(`/sources/${response.data?.slug ?? draft.slug}`)
        }
    }

    return (
        <Card view="outlined" className={styles.card} qa="source-wizard">
            <Flex direction="column" gap="spacing-6">
                <div className={styles.steps}>
                    <Stepper value={step} onUpdate={(id) => setStep(id as StepId)}>
                        {STEPS.map((s, index) => (
                            <Stepper.Item
                                key={s.id}
                                id={s.id}
                                view={index < stepIndex ? 'success' : 'idle'}
                                // Linear: never jump forward past an unfilled step.
                                disabled={index > stepIndex}
                            >
                                {s.title}
                            </Stepper.Item>
                        ))}
                    </Stepper>
                    {/*
                     * Directly under the stepper, not below the step body: the
                     * steps differ wildly in height -- a column list runs many
                     * screens where naming is three fields -- so at the bottom
                     * Back/Next landed somewhere different every time, and on
                     * the long ones off-screen entirely.
                     */}
                    <Flex justifyContent="space-between">
                        {/* Step 1 has no Back, so Cancel takes that slot and leads
                            out of the wizard entirely -- a cross rather than a
                            chevron, since it does not step anywhere. */}
                        <Button
                            view="outlined"
                            size="s"
                            qa="source-wizard-back"
                            onClick={stepIndex === 0 ? cancel : goBack}
                        >
                            <Button.Icon side="start">{stepIndex === 0 ? <Xmark /> : <ChevronLeft />}</Button.Icon>
                            {stepIndex === 0 ? 'Cancel' : 'Back'}
                        </Button>
                        {/* The commit button's icon sits on the start side,
                            where Next's chevron is end: it commits rather than
                            advances, so it should not read as another step to
                            the right. */}
                        {step === 'review' ? (
                            <SubmitButton
                                view="action"
                                size="s"
                                qa="source-wizard-submit"
                                loading={saving}
                                icon={<Check />}
                                onClick={submit}
                            >
                                {source ? 'Save' : 'Create'}
                            </SubmitButton>
                        ) : (
                            <Button
                                view="action"
                                size="s"
                                qa="source-wizard-next"
                                onClick={goNext}
                                disabled={!draft.connectionSlug && !connectionHidden}
                            >
                                Next
                                <Button.Icon side="end">
                                    <ChevronRight />
                                </Button.Icon>
                            </Button>
                        )}
                    </Flex>
                </div>

                {step === 'connection' && (
                    <ConnectionStep
                        draft={draft}
                        onChange={change}
                        selected={connection}
                        onSelect={setConnection}
                        errors={errors}
                        editing={editing}
                        hidden={connectionHidden}
                    />
                )}
                {step === 'columns' && (
                    <ColumnsStep
                        draft={draft}
                        onChange={change}
                        showValidation={showColumnValidation}
                        autoloadedRef={autoloaded}
                    />
                )}
                {step === 'settings' && <SettingsStep draft={draft} onChange={change} errors={errors} />}
                {step === 'naming' && <NamingStep draft={draft} onChange={change} errors={errors} editing={editing} />}
                {step === 'review' && <SourceSummary draft={draft} connectionName={connectionName} />}
            </Flex>
        </Card>
    )
}
