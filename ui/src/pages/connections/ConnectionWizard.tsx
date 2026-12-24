import { useMemo, useRef, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { Alert, Button, Card, Flex, Select, Stepper, Text, TextArea, TextInput } from '@gravity-ui/uikit'
import { Check, ChevronLeft, ChevronRight, Xmark } from '@gravity-ui/icons'

import {
    CONNECTION_KINDS,
    KIND_LABELS,
    createConnection,
    kubernetesAuthMode,
    updateConnection,
    type Connection,
    type ConnectionData,
    type SecretPatch,
} from '@/api/connections'
import { fieldMessage } from '@/api/refusal'
import { slugError as slugFormatError, slugify } from '@/api/slug'
import { useAppConfig } from '@/app/BootstrapProvider'
import { useResponseToast } from '@/app/useResponseToast'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { DockerForm, dockerDefaults } from './kinds/DockerForm'
import { KubernetesForm, kubernetesDefaults } from './kinds/KubernetesForm'
import { SqlKindForm, sqlKindDefaults } from './kinds/SqlKindForm'
import { followHttps } from './defaultPort'
import type { FieldErrors } from './kinds/types'
import { stepOfErrors, validateStep, withoutChanged, type StepId } from './connectionValidation'
import { ConnectionSummary, type SecretState } from './ConnectionSummary'
import { ContextsPanel } from './ContextsPanel'
import { useContextFilter } from './useContextFilter'
import { MatchedContextsValue } from './MatchedContextsValue'
import { ShowContextsPanel } from './ShowContextsPanel'
import { secretsForKind } from './fieldSpecs'
import { KindBadge } from './KindIcon'
import { MatchedContextsPanel } from './MatchedContextsPanel'
import { secretReentry } from './retarget'
import { TestConnectionPanel } from './TestConnectionPanel'
import { useConnectionTest } from './useConnectionTest'
import { useKubeContexts } from './useKubeContexts'
import styles from './ConnectionWizard.module.css'

const STEPS: { id: StepId; title: string }[] = [
    { id: 'target', title: 'Target' },
    { id: 'naming', title: 'Naming' },
    { id: 'review', title: 'Review' },
]

function defaultsFor(kind: string, kubeconfigEnabled: boolean): ConnectionData {
    switch (kind) {
        case 'clickhouse':
            return sqlKindDefaults()
        case 'starrocks':
            // No user: `default` is the account of ClickHouse, and StarRocks has no
            // name that is safe to offer.
            return { ...sqlKindDefaults(), port: 9030, user: '' }
        case 'docker':
            return dockerDefaults()
        case 'kubernetes':
            return kubernetesDefaults(kubeconfigEnabled)
        default:
            return {}
    }
}

/**
 * What the review step says about each secret, derived from the sparse patch:
 * a key absent from the patch is untouched and keeps whatever is stored.
 */
function reviewSecretStates(
    kind: string,
    data: ConnectionData,
    secrets: SecretPatch,
    connection?: Connection,
): Record<string, SecretState> {
    const out: Record<string, SecretState> = {}
    for (const { key } of secretsForKind(kind, data)) {
        const touched = Object.prototype.hasOwnProperty.call(secrets, key)
        if (touched) {
            out[key] = secrets[key]
                ? { theme: 'info', text: 'will be set' }
                : { theme: 'danger', text: 'will be cleared' }
            continue
        }
        const reentry = secretReentry(connection, data, secrets, key)
        if (reentry === 'reenter') {
            out[key] = { theme: 'danger', text: 'enter again — the address changed' }
            continue
        }
        if (reentry === 'carry') {
            out[key] = { theme: 'warning', text: 'unchanged — sent to the new address' }
            continue
        }
        const stored = connection?.secrets?.[key]
        if (stored?.unreadable) {
            out[key] = { theme: 'warning', text: 'unreadable — unchanged' }
        } else if (stored?.set) {
            out[key] = { theme: 'success', text: 'unchanged' }
        } else {
            out[key] = { theme: 'unknown', text: 'not set' }
        }
    }
    return out
}

interface ConnectionWizardProps {
    /** Present when editing. */
    connection?: Connection
}

export function ConnectionWizard({ connection }: ConnectionWizardProps) {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const config = useAppConfig()

    const [step, setStep] = useState<StepId>('target')
    const [errors, setErrors] = useState<FieldErrors>({})
    /**
     * What the server refused at the last save, shown above the step as well as
     * on the fields: a field that no control shows must not go unsaid.
     */
    const [rejected, setRejected] = useState<string[]>([])
    const forget = (field: string) => setErrors(({ [field]: _, ...rest }) => rest)
    const [kind, setKind] = useState<string>(connection?.kind ?? '')
    const [data, setData] = useState<ConnectionData>(connection ? { ...connection.data } : {})
    // Starts empty on edit: an untouched secret is absent, so the server keeps it.
    const [secrets, setSecrets] = useState<SecretPatch>({})
    const [name, setName] = useState(connection?.name ?? '')
    const [slug, setSlug] = useState(connection?.slug ?? '')
    const [description, setDescription] = useState(connection?.description ?? '')

    /*
     * An untouched slug follows the name, so the common case is one field.
     * "Touched" latches on the first manual edit and never unlatches: once
     * somebody has chosen a slug, a later name edit must not overwrite it.
     *
     * Editing starts latched -- the stored slug is a deliberate choice and an
     * existing address besides.
     */
    const [slugTouched, setSlugTouched] = useState(Boolean(connection))

    const changeName = (next: string) => {
        setName(next)
        forget('name')
        if (!slugTouched) {
            setSlug(slugify(next))
            forget('slug')
        }
    }

    const changeDescription = (next: string) => {
        setDescription(next)
        forget('description')
    }

    const changeSlug = (next: string) => {
        setSlugTouched(true)
        setSlug(next)
        forget('slug')
    }

    // Silent while empty: an empty slug on create is built by the server.
    const slugError = slugFormatError(slug)
    const [saving, setSaving] = useState(false)

    const stepIndex = STEPS.findIndex((s) => s.id === step)
    const test = useConnectionTest({ kind, data, secrets, connection })
    // A kubeconfig is many clusters: it is listed and tested by context.
    const byContext = kind === 'kubernetes' && kubernetesAuthMode(data) === 'kubeconfig'
    const kube = useKubeContexts({ kind, data, secrets, connection })

    // Editing came from the connection, creating came from the list.
    const cancel = () => navigate(connection ? `/connections/${connection.slug}` : '/connections')

    // True from the first time somebody types a port. Here and not in the kind
    // form: the form unmounts between the steps.
    const portTouched = useRef(false)

    const onDataChange = (next: ConnectionData) => {
        if (next.port !== data.port) {
            portTouched.current = true
        }
        const followed = followHttps(kind, Boolean(connection), portTouched.current, data, next)
        setData(followed)
        setErrors((current) => withoutChanged(current, data, followed))
    }

    const onSecretsChange = (next: SecretPatch) => {
        setSecrets(next)
        setErrors((current) => withoutChanged(current, secrets, next))
    }

    const contextFilter = useContextFilter(String(data.context_filter ?? ''), (filter) =>
        onDataChange({ ...data, context_filter: filter }),
    )

    /** Gate on leaving a step, so nothing invalid is carried forward. */
    const goNext = () => {
        const found = validateStep(
            step,
            { connection, kind, data, secrets, name, slug },
            { kubeconfigEnabled: config.kubeconfig.enabled, inCluster: config.in_cluster },
        )
        setErrors(found)
        setRejected([])
        if (Object.keys(found).length === 0) {
            setStep(step === 'target' ? 'naming' : 'review')
        }
    }

    const onKindChange = (next: string) => {
        portTouched.current = false
        setKind(next)
        setData(defaultsFor(next, config.kubeconfig.enabled))
        setSecrets({})
        setErrors({})
        setRejected([])
    }

    const KindForm = useMemo(() => {
        switch (kind) {
            case 'clickhouse':
            case 'starrocks':
                return SqlKindForm
            case 'docker':
                return DockerForm
            case 'kubernetes':
                return KubernetesForm
            default:
                return null
        }
    }, [kind])

    const submit = async () => {
        setSaving(true)
        setErrors({})
        setRejected([])
        const payload = { kind, slug: connection ? connection.slug : slug, name, description, data, secrets }
        const response = connection ? await updateConnection(connection.slug, payload) : await createConnection(payload)
        setSaving(false)

        // Field errors arrive with result:true; they belong on the fields, and
        // the user is sent back to the step that owns them.
        if (response.result && !response.validation.result) {
            const fields = response.validation.fields
            const messages = [
                ...response.validation.non_field,
                ...Object.entries(fields).map(([field, message]) => fieldMessage(field, message)),
            ]
            setErrors(fields)
            setRejected(messages.length > 0 ? messages : ['The server gave no reason'])
            if (Object.keys(fields).length > 0) {
                setStep(stepOfErrors(fields))
            }
            return
        }

        toast(response)
        if (response.result) {
            // A created connection may have a slug the server picked.
            navigate(response.data?.slug ? `/connections/${response.data.slug}` : '/connections')
        }
    }

    // The aside only exists once there are contexts to show, so an ordinary
    // connection form never pays for the wider layout.
    let aside = null
    if (byContext && kube.contexts) {
        aside = <ContextsPanel source={kube} onToggle={contextFilter.toggle} />
    } else if (!byContext && test.contexts) {
        aside = <MatchedContextsPanel contexts={test.contexts} />
    }

    return (
        <div className={aside ? styles.layoutWithAside : styles.layout}>
            <Card view="outlined" className={styles.card} qa="connection-wizard">
                <Flex direction="column" gap="spacing-6">
                    <div className={styles.steps}>
                        <Stepper value={step} onUpdate={(id) => setStep(id as StepId)}>
                            {STEPS.map((s, index) => (
                                <Stepper.Item
                                    key={s.id}
                                    id={s.id}
                                    // Ticked once passed; the rest stay dashed.
                                    view={index < stepIndex ? 'success' : 'idle'}
                                    // Linear: never jump forward past an unfilled step.
                                    disabled={index > stepIndex}
                                >
                                    {s.title}
                                </Stepper.Item>
                            ))}
                        </Stepper>

                        {/*
                         * One nav row for every step, directly under the stepper:
                         * per-step rows at the bottom of each form moved with the
                         * form's height, so Back/Next sat somewhere different on
                         * every step -- and below the fold on the long ones.
                         *
                         * Step 1 has no Back, so Cancel takes that slot and leads
                         * out of the wizard entirely.
                         */}
                        <Flex justifyContent="space-between">
                            <Button
                                view="outlined"
                                size="s"
                                qa="connection-wizard-back"
                                onClick={
                                    step === 'target' ? cancel : () => setStep(step === 'naming' ? 'target' : 'naming')
                                }
                            >
                                {/* A cross, not a chevron, on step 1: Cancel leaves the
                                wizard rather than stepping back through it. */}
                                <Button.Icon side="start">
                                    {step === 'target' ? <Xmark /> : <ChevronLeft />}
                                </Button.Icon>
                                {step === 'target' ? 'Cancel' : 'Back'}
                            </Button>
                            {/* The commit button's icon sits on the start side,
                            where Next's chevron is end: it commits rather than
                            advances, so it should not read as another step to
                            the right. */}
                            {step === 'review' ? (
                                <SubmitButton
                                    view="action"
                                    size="s"
                                    qa="connection-wizard-submit"
                                    loading={saving}
                                    icon={<Check />}
                                    onClick={submit}
                                >
                                    {connection ? 'Save' : 'Create'}
                                </SubmitButton>
                            ) : (
                                <Button view="action" size="s" qa="connection-wizard-next" onClick={goNext}>
                                    Next
                                    <Button.Icon side="end">
                                        <ChevronRight />
                                    </Button.Icon>
                                </Button>
                            )}
                        </Flex>
                    </div>

                    {rejected.length > 0 && (
                        <Alert
                            theme="danger"
                            title="The connection was not saved"
                            message={
                                <Flex direction="column" gap="spacing-1">
                                    {rejected.map((message) => (
                                        <span key={message}>{message}</span>
                                    ))}
                                </Flex>
                            }
                            qa="connection-wizard-rejected"
                        />
                    )}

                    {step === 'target' && (
                        <Flex direction="column" gap="spacing-5">
                            <FormField label="Kind" error={errors.kind} required>
                                {() => (
                                    <Select
                                        qa="connection-kind"
                                        value={kind ? [kind] : []}
                                        onUpdate={(v) => onKindChange(v[0] ?? '')}
                                        options={CONNECTION_KINDS.map((k) => ({ value: k, content: KIND_LABELS[k] }))}
                                        placeholder="Select a connection kind…"
                                        // Kind is immutable once the connection exists.
                                        disabled={Boolean(connection)}
                                        width="max"
                                        validationState={errors.kind ? 'invalid' : undefined}
                                        renderOption={(option) => <KindBadge kind={option.value} />}
                                        renderSelectedOptions={([option]) =>
                                            option && <KindBadge kind={option.value} />
                                        }
                                    />
                                )}
                            </FormField>

                            {KindForm && (
                                <KindForm
                                    connection={connection}
                                    data={data}
                                    onDataChange={onDataChange}
                                    secrets={secrets}
                                    onSecretsChange={onSecretsChange}
                                    errors={errors}
                                    contextFilter={contextFilter}
                                    testedContexts={byContext ? (kube.contexts ?? undefined) : test.contexts?.matched}
                                />
                            )}

                            {byContext && (
                                <ShowContextsPanel loading={kube.loading} error={kube.error} onShow={kube.load} />
                            )}
                            {kind && !byContext && (
                                <TestConnectionPanel
                                    loading={test.loading}
                                    verdict={test.verdict}
                                    note={test.note}
                                    onRun={test.run}
                                />
                            )}
                        </Flex>
                    )}

                    {step === 'naming' && (
                        <Flex direction="column" gap="spacing-5">
                            <FormField label="Name" error={errors.name} required>
                                {(id) => (
                                    <TextInput
                                        id={id}
                                        value={name}
                                        onUpdate={changeName}
                                        validationState={errors.name ? 'invalid' : undefined}
                                        autoFocus
                                    />
                                )}
                            </FormField>
                            <Flex direction="column" gap="spacing-1">
                                <FormField label="Slug" error={errors.slug ?? slugError}>
                                    {(id) => (
                                        <TextInput
                                            id={id}
                                            value={slug}
                                            onUpdate={changeSlug}
                                            validationState={errors.slug || slugError ? 'invalid' : undefined}
                                            placeholder="my-connection-name"
                                            disabled={Boolean(connection)}
                                        />
                                    )}
                                </FormField>
                                <Text variant="body-1" color="secondary">
                                    {connection
                                        ? 'The slug is this connection’s address and cannot be changed after creation.'
                                        : 'Lowercase letters, digits and hyphens, starting with a letter. This becomes the connection’s address and cannot be changed later. Left empty, one is made from the name.'}
                                </Text>
                            </Flex>
                            <FormField label="Description" error={errors.description}>
                                {(id) => <TextArea id={id} value={description} onUpdate={changeDescription} rows={3} />}
                            </FormField>
                        </Flex>
                    )}

                    {step === 'review' && (
                        <Flex direction="column" gap="spacing-8">
                            <ConnectionSummary
                                kind={kind}
                                name={name}
                                description={description}
                                data={data}
                                targetExtras={
                                    byContext
                                        ? [{ name: 'Matched contexts', value: <MatchedContextsValue source={kube} /> }]
                                        : undefined
                                }
                                secretStates={reviewSecretStates(kind, data, secrets, connection)}
                                secretsNote={
                                    connection
                                        ? 'Only the secrets you changed are sent; the rest keep their stored values.'
                                        : 'Stored write-only — only whether one is set can be shown afterwards.'
                                }
                            />
                        </Flex>
                    )}
                </Flex>
            </Card>

            {/* Only rendered on the target step; the later steps have no test
                results to sit beside. */}
            {aside && step === 'target' && <aside className={styles.aside}>{aside}</aside>}
        </div>
    )
}
