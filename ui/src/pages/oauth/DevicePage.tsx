import { useState, type FormEvent } from 'react'
import { Alert, Card, Flex, Text, TextInput } from '@gravity-ui/uikit'
import { ArrowRight, Check, Xmark } from '@gravity-ui/icons'

import { approveDevice, denyDevice, lookupDeviceCode, type DeviceConsent } from '@/api/oauth'
import type { UIResponse } from '@/api/http'
import { unshownRefusals } from '@/api/refusal'
import { Timestamp } from '@/components/common/Timestamp'
import { useDocumentTitle } from '@/app/useDocumentTitle'
import { useResponseToast } from '@/app/useResponseToast'
import { EmptyState } from '@/components/common/EmptyState'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { Frame } from './ConsentPage'
import { defaultUntil, draftProblem, grantFor, isFramed, type GrantDraft } from './consent'
import { GRANT_FIELDS, GrantFields } from './GrantFields'
import styles from './ConsentPage.module.css'

const TITLE = 'Sign in to telescopectl'

type Status =
    | { kind: 'code' }
    | { kind: 'ready'; consent: DeviceConsent }
    | { kind: 'done'; approved: boolean }
    | { kind: 'closed'; message: string }

/** A length in seconds as the reader says it: whole days, else whole hours. */
export function spokenLength(seconds: number): string {
    const day = 24 * 60 * 60
    if (seconds >= day && seconds % day === 0) {
        const days = seconds / day
        return days === 1 ? '1 day' : `${days} days`
    }
    const hours = Math.max(1, Math.round(seconds / 3600))
    return hours === 1 ? '1 hour' : `${hours} hours`
}

/**
 * The page of the device flow: telescopectl runs on a machine with no browser,
 * shows a short code, and the person types it here. Outside the app shell and
 * never inside a frame, as the consent screen.
 */
export function DevicePage() {
    useDocumentTitle(TITLE)
    const framed = isFramed(window)
    const [status, setStatus] = useState<Status>({ kind: 'code' })

    if (framed) {
        return (
            <Frame title={TITLE}>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason="failed"
                        size="m"
                        title="This page does not work inside another page"
                        description="Open Telescope in its own tab and type the code there."
                        qa="device-framed"
                    />
                </Card>
            </Frame>
        )
    }

    if (status.kind === 'done') {
        return (
            <Frame title={TITLE}>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason={status.approved ? 'empty' : 'not-found'}
                        size="m"
                        title={status.approved ? 'telescopectl is signed in' : 'The sign-in is denied'}
                        description={
                            status.approved
                                ? 'Go back to telescopectl. You can close this page.'
                                : 'telescopectl gets no access. You can close this page.'
                        }
                        qa={status.approved ? 'device-approved' : 'device-denied'}
                    />
                </Card>
            </Frame>
        )
    }
    if (status.kind === 'closed') {
        return (
            <Frame title={TITLE}>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason="not-found"
                        size="m"
                        title="Nothing to approve here"
                        description={status.message}
                        actions={[{ text: 'Type another code', onClick: () => setStatus({ kind: 'code' }) }]}
                        qa="device-closed"
                    />
                </Card>
            </Frame>
        )
    }
    if (status.kind === 'ready') {
        return (
            <Frame title={TITLE}>
                <DeviceForm
                    consent={status.consent}
                    onDone={(approved) => setStatus({ kind: 'done', approved })}
                    onClosed={(message) => setStatus({ kind: 'closed', message })}
                />
            </Frame>
        )
    }
    return (
        <Frame title={TITLE}>
            <CodeForm onFound={(consent) => setStatus({ kind: 'ready', consent })} />
        </Frame>
    )
}

function CodeForm({ onFound }: { onFound: (consent: DeviceConsent) => void }) {
    const toast = useResponseToast()
    const [code, setCode] = useState('')
    const [error, setError] = useState('')
    const [busy, setBusy] = useState(false)

    const submit = async (e: FormEvent) => {
        e.preventDefault()
        if (busy || code.trim() === '') {
            return
        }
        setError('')
        setBusy(true)
        const r = await lookupDeviceCode(code.trim())
        setBusy(false)
        if (r.result && !r.validation.result) {
            setError(
                [r.validation.fields.user_code, ...unshownRefusals(r.validation, ['user_code'])]
                    .filter(Boolean)
                    .join(', '),
            )
            return
        }
        if (r.result && r.data) {
            onFound(r.data)
            return
        }
        toast(r)
    }

    return (
        <Card view="outlined" className={styles.card}>
            <form onSubmit={submit}>
                <Flex direction="column" gap="spacing-4">
                    <Text variant="body-1" color="secondary">
                        Type the code that telescopectl shows. Type it only if you started the sign-in yourself.
                    </Text>
                    <FormField label="Code" error={error} required qa="device-code">
                        {(id) => (
                            <TextInput
                                id={id}
                                size="l"
                                value={code}
                                onUpdate={setCode}
                                placeholder="XXXX-XXXX"
                                autoFocus
                                autoComplete={false}
                                validationState={error ? 'invalid' : undefined}
                            />
                        )}
                    </FormField>
                    <Flex justifyContent="flex-end">
                        <SubmitButton
                            view="action"
                            size="l"
                            type="submit"
                            loading={busy}
                            disabled={busy || code.trim() === ''}
                            icon={<ArrowRight />}
                            iconSide="end"
                            qa="device-continue"
                        >
                            Continue
                        </SubmitButton>
                    </Flex>
                </Flex>
            </form>
        </Card>
    )
}

interface DeviceFormProps {
    consent: DeviceConsent
    onDone: (approved: boolean) => void
    onClosed: (message: string) => void
}

function DeviceForm({ consent, onDone, onClosed }: DeviceFormProps) {
    const toast = useResponseToast()
    const { sets, manage_default_ttl_seconds: defaultTtl, manage_max_ttl_seconds: maxTtl } = consent
    const first = sets[0]
    const [draft, setDraft] = useState<GrantDraft>(() => ({
        name: consent.request.name_hint,
        set: sets.length > 1 ? '' : first.name,
        rawQuery: false,
        chosen: false,
        sources: [],
        until: defaultUntil(first, defaultTtl, maxTtl),
    }))
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [busy, setBusy] = useState<'approve' | 'deny' | null>(null)

    const set = sets.find((s) => s.name === draft.set) ?? first
    const problem = draftProblem(draft, set)

    const finish = (response: UIResponse<never>, approved: boolean) => {
        setBusy(null)
        if (response.result && !response.validation.result) {
            setErrors({
                ...response.validation.fields,
                form: unshownRefusals(response.validation, GRANT_FIELDS).join(', '),
            })
            return
        }
        if (response.result) {
            onDone(approved)
            return
        }
        if (response.transportError || response.systemLimit) {
            toast(response)
            return
        }
        onClosed(response.errors.join(', '))
    }

    const approve = async () => {
        setErrors({})
        setBusy('approve')
        finish(await approveDevice(consent.request.id, grantFor(draft, set)), true)
    }

    const deny = async () => {
        setBusy('deny')
        finish(await denyDevice(consent.request.id), false)
    }

    return (
        <Flex direction="column" gap="spacing-4">
            <Card view="outlined" className={styles.card} qa="device-client">
                <Flex direction="column" gap="spacing-3">
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="subheader-2">A program that calls itself telescopectl</Text>
                        <Text variant="body-1" color="secondary">
                            asks for access to Telescope as you, from another device.
                        </Text>
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="body-1" color="secondary">
                            Started from
                        </Text>
                        <Text variant="code-1" className={styles.address} qa="device-addr">
                            {consent.client_addr}
                        </Text>
                        <Text variant="body-1" color="secondary" qa="device-requested-at">
                            at <Timestamp value={consent.requested_at} />
                        </Text>
                    </Flex>
                    <Alert
                        theme="warning"
                        view="outlined"
                        message="Allow only a sign-in that you started yourself, just now. Somebody who sends you a code and asks you to type it here gets access as you."
                    />
                </Flex>
            </Card>

            <Card view="outlined" className={styles.card}>
                <Flex direction="column" gap="spacing-5">
                    <GrantFields
                        sets={sets}
                        draft={draft}
                        setDraft={setDraft}
                        errors={errors}
                        onSetChange={() => setErrors({})}
                        defaultTtl={defaultTtl}
                        maxTtl={maxTtl}
                        qa="device"
                        namePlaceholder={consent.request.client_name}
                    />

                    <Alert
                        theme="info"
                        view="outlined"
                        message={`A sign-in with a code ends after ${spokenLength(consent.max_ttl_seconds)} at the latest, whatever you pick here. You can change it, or revoke it, in Settings → MCP connections.`}
                    />

                    {errors.form && (
                        <Text variant="body-1" className={styles.error}>
                            {errors.form}
                        </Text>
                    )}

                    <Flex justifyContent="flex-end" gap="spacing-2" alignItems="center">
                        {problem && (
                            <Text variant="body-1" color="secondary" className={styles.problem}>
                                {problem}
                            </Text>
                        )}
                        <SubmitButton
                            view="outlined"
                            size="l"
                            loading={busy === 'deny'}
                            disabled={busy !== null}
                            onClick={deny}
                            icon={<Xmark />}
                            qa="device-deny"
                        >
                            Deny
                        </SubmitButton>
                        <SubmitButton
                            view="action"
                            size="l"
                            loading={busy === 'approve'}
                            disabled={busy !== null || problem !== ''}
                            onClick={approve}
                            icon={<Check />}
                            qa="device-approve"
                        >
                            Allow
                        </SubmitButton>
                    </Flex>
                </Flex>
            </Card>
        </Flex>
    )
}
