import { useState, type ReactNode } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Alert, Button, Card, Flex, Skeleton, Text } from '@gravity-ui/uikit'
import { Check, Xmark } from '@gravity-ui/icons'

import { approveConsent, denyConsent, getConsent, type Consent, type Decision } from '@/api/oauth'
import type { UIResponse } from '@/api/http'
import { unshownRefusals } from '@/api/refusal'
import markDark from '@/assets/site-mark-dark.svg'
import markLight from '@/assets/site-mark-light.svg'
import { useThemeControl } from '@/app/theme'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useDocumentTitle } from '@/app/useDocumentTitle'
import { useResponseToast } from '@/app/useResponseToast'
import { EmptyState } from '@/components/common/EmptyState'
import { SubmitButton } from '@/components/common/SubmitButton'
import { clientHost, isFramed, defaultUntil, draftProblem, grantFor, type GrantDraft } from './consent'
import { GRANT_FIELDS, GrantFields, GrantFieldsSkeleton } from './GrantFields'
import styles from './ConsentPage.module.css'

type Status =
    | { kind: 'loading' }
    | { kind: 'ready'; consent: Consent }
    /** The request is spent, expired or somebody else's: nothing to decide. */
    | { kind: 'closed'; message: string }
    | { kind: 'unreachable'; message: string }

const NO_REQUEST = 'This page opens from an MCP client. Start the connection from the client again.'

/** The frame every state of the page is drawn in: the mark, a heading, one column. */
export function Frame({ children, title = 'Connect an MCP client' }: { children: ReactNode; title?: string }) {
    const { theme } = useThemeControl()
    return (
        <div className={styles.page}>
            <main className={styles.column}>
                <Flex gap="spacing-3" alignItems="center">
                    <img src={theme === 'dark' ? markDark : markLight} alt="" className={styles.mark} />
                    <Text variant="header-1" as="h1" className={styles.heading}>
                        {title}
                    </Text>
                </Flex>
                {children}
            </main>
        </div>
    )
}

/**
 * The consent screen of the OAuth server: an MCP client asks for access to
 * Telescope as the signed-in user, and the user picks what it gets.
 *
 * Outside the app shell on purpose. Nothing here navigates into the app, and a
 * person deciding whether to let a program in should see only that question.
 * The server sends the page with a no-framing policy, so it cannot be drawn
 * inside another site and clicked through. The page checks for a frame too,
 * and inside one it loads nothing and shows no form: an embedded application
 * can route here with no new document, where the policy of the server is not
 * asked again.
 */
export function ConsentPage() {
    useDocumentTitle('Connect an MCP client')
    const [params] = useSearchParams()
    const requestId = params.get('request') ?? ''
    const framed = isFramed(window)
    const [status, setStatus] = useState<Status>(
        requestId ? { kind: 'loading' } : { kind: 'closed', message: NO_REQUEST },
    )
    const [attempt, setAttempt] = useState(0)

    useAbortableEffect(
        (signal) => {
            if (!requestId || framed) {
                return
            }
            setStatus({ kind: 'loading' })
            void getConsent(requestId, signal).then((r) => {
                if (r.aborted) {
                    return
                }
                if (r.result && r.data) {
                    setStatus({ kind: 'ready', consent: r.data })
                    return
                }
                const message = r.errors.join(', ')
                setStatus(
                    r.transportError || r.systemLimit ? { kind: 'unreachable', message } : { kind: 'closed', message },
                )
            })
        },
        [requestId, attempt, framed],
    )

    if (framed) {
        return (
            <Frame>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason="failed"
                        size="m"
                        title="This page does not work inside another page"
                        description="Open Telescope in its own tab and start the connection from the client again."
                        qa="consent-framed"
                    />
                </Card>
            </Frame>
        )
    }

    if (status.kind === 'loading') {
        return (
            <Frame>
                <ConsentSkeleton />
            </Frame>
        )
    }
    if (status.kind === 'unreachable') {
        return (
            <Frame>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason="failed"
                        size="m"
                        title="Could not load the request"
                        description={status.message}
                        actions={[{ text: 'Retry', onClick: () => setAttempt((n) => n + 1) }]}
                        qa="consent-unreachable"
                    />
                </Card>
            </Frame>
        )
    }
    if (status.kind === 'closed') {
        return (
            <Frame>
                <Card view="outlined" className={styles.card}>
                    <EmptyState
                        reason="not-found"
                        size="m"
                        title="Nothing to approve here"
                        description={status.message}
                        qa="consent-closed"
                    />
                </Card>
            </Frame>
        )
    }
    return (
        <Frame title={status.consent.request.cli ? 'Sign in to telescopectl' : undefined}>
            <ConsentForm consent={status.consent} onClosed={(message) => setStatus({ kind: 'closed', message })} />
        </Frame>
    )
}

/** Who asks, and where the answer goes. */
function ClientCard({ consent }: { consent: Consent }) {
    const { request } = consent
    const host = clientHost(request.client_id)
    return (
        <Card view="outlined" className={styles.card} qa="consent-client">
            <Flex direction="column" gap="spacing-3">
                <Flex direction="column" gap="spacing-1">
                    <Text variant="subheader-2">
                        {request.cli
                            ? 'A local program (calls itself telescopectl)'
                            : request.builtin
                              ? 'A local program'
                              : request.client_name}
                    </Text>
                    <Text variant="body-1" color="secondary">
                        {request.builtin
                            ? 'A program on your computer asks for access to Telescope as you. Telescope cannot tell which program it is. Go on only if you started this yourself, just now.'
                            : `asks for access to Telescope as you.${host ? ` It names itself at ${host}.` : ''}`}
                    </Text>
                </Flex>
                <Flex direction="column" gap="spacing-1">
                    <Text variant="body-1" color="secondary">
                        The answer goes to
                    </Text>
                    <Text variant="code-1" className={styles.address} qa="consent-redirect">
                        {request.redirect_uri}
                    </Text>
                </Flex>
            </Flex>
        </Card>
    )
}

interface ConsentFormProps {
    consent: Consent
    onClosed: (message: string) => void
}

function ConsentForm({ consent, onClosed }: ConsentFormProps) {
    const toast = useResponseToast()
    const { sets, manage_default_ttl_seconds: defaultTtl, manage_max_ttl_seconds: maxTtl } = consent
    const first = sets[0]
    const cli = consent.request.cli
    // telescopectl starts with no set chosen: every permission or read only is
    // the reader's own choice, never a default. A sign-in that asked for read
    // only (login --read-only) is offered that set alone, so it is chosen.
    const [draft, setDraft] = useState<GrantDraft>(() => ({
        name: cli ? consent.request.name_hint : '',
        set: cli && sets.length > 1 ? '' : first.name,
        rawQuery: false,
        chosen: false,
        sources: [],
        until: defaultUntil(first, defaultTtl, maxTtl),
    }))
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [busy, setBusy] = useState<'approve' | 'deny' | null>(null)
    // Set once the browser has been told to leave: the buttons stay off, since
    // the request is decided and a second press could only fail.
    const [leaving, setLeaving] = useState(false)

    const set = sets.find((s) => s.name === draft.set) ?? first
    const problem = draftProblem(draft, set)

    const finish = (response: UIResponse<Decision>) => {
        setBusy(null)
        if (response.result && !response.validation.result) {
            setErrors({
                ...response.validation.fields,
                form: unshownRefusals(response.validation, GRANT_FIELDS).join(', '),
            })
            return
        }
        if (response.result && response.data?.redirect) {
            setLeaving(true)
            // The client's own address, as registered and as shown above; the
            // server built it, with the code or the refusal in the query.
            window.location.assign(response.data.redirect)
            return
        }
        if (response.transportError || response.systemLimit) {
            toast(response)
            return
        }
        // The server said no to the request itself: it expired or was decided
        // in another tab while this one was open.
        onClosed(response.errors.join(', '))
    }

    const approve = async () => {
        setErrors({})
        setBusy('approve')
        finish(await approveConsent(consent.request.id, grantFor(draft, set)))
    }

    const deny = async () => {
        setBusy('deny')
        finish(await denyConsent(consent.request.id))
    }

    return (
        <Flex direction="column" gap="spacing-4">
            <ClientCard consent={consent} />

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
                        qa="consent"
                        namePlaceholder={consent.request.client_name}
                    />

                    <Alert
                        theme="info"
                        view="outlined"
                        message={`“All” follows you: it covers what you can reach at the time of each request, and never more. You can change this later, or revoke the ${cli ? 'sign-in' : 'connection'}, in Settings → MCP connections.`}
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
                            disabled={busy !== null || leaving}
                            onClick={deny}
                            icon={<Xmark />}
                            qa="consent-deny"
                        >
                            Deny
                        </SubmitButton>
                        <SubmitButton
                            view="action"
                            size="l"
                            loading={busy === 'approve'}
                            disabled={busy !== null || leaving || problem !== ''}
                            onClick={approve}
                            icon={<Check />}
                            qa="consent-approve"
                        >
                            Allow
                        </SubmitButton>
                    </Flex>
                </Flex>
            </Card>
        </Flex>
    )
}

/** The form with its own headings and buttons, and bars only where the request's values go. */
function ConsentSkeleton() {
    return (
        <Flex direction="column" gap="spacing-4" qa="consent-skeleton">
            <Card view="outlined" className={styles.card}>
                <Flex direction="column" gap="spacing-3">
                    <Flex direction="column" gap="spacing-1">
                        <Skeleton width={180} height={20} />
                        <Skeleton width="80%" height={16} />
                    </Flex>
                    <Flex direction="column" gap="spacing-1">
                        <Text variant="body-1" color="secondary">
                            The answer goes to
                        </Text>
                        <Skeleton width="60%" height={16} />
                    </Flex>
                </Flex>
            </Card>
            <Card view="outlined" className={styles.card}>
                <Flex direction="column" gap="spacing-5">
                    <GrantFieldsSkeleton />
                    <Flex justifyContent="flex-end" gap="spacing-2">
                        <Button view="outlined" size="l" disabled>
                            <Button.Icon>
                                <Xmark />
                            </Button.Icon>
                            Deny
                        </Button>
                        <Button view="action" size="l" disabled>
                            <Button.Icon>
                                <Check />
                            </Button.Icon>
                            Allow
                        </Button>
                    </Flex>
                </Flex>
            </Card>
        </Flex>
    )
}
