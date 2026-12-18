import { useMemo, useState } from 'react'
import { Alert, Dialog, Flex, Text } from '@gravity-ui/uikit'

import { getMcpConnection, updateMcpConnection, type McpConnection, type McpConnectionForm } from '@/api/oauth'
import { unshownRefusals } from '@/api/refusal'
import { formatDateTime } from '@/app/datetime'
import { useAbortableEffect } from '@/app/useAbortableEffect'
import { useResponseToast } from '@/app/useResponseToast'
import { draftFromConnection, draftProblem, grantFor, keepChoice, type GrantDraft } from '@/pages/oauth/consent'
import { GRANT_FIELDS, GrantFields, GrantFieldsSkeleton } from '@/pages/oauth/GrantFields'
import styles from './McpConnectionDialog.module.css'

interface McpConnectionDialogProps {
    /** The row that was opened: the name for the caption while the form loads. */
    connection: McpConnection
    onClose: () => void
    onSaved: () => void
}

type Status = { kind: 'loading' } | { kind: 'ready'; form: McpConnectionForm } | { kind: 'failed'; message: string }

/**
 * Changes one MCP connection: its name and what it may do. The same form as
 * the consent screen, and the same rules on the server. The connection keeps
 * its tokens, so the client goes on working and has the new permissions with
 * its next request.
 */
export function McpConnectionDialog({ connection, onClose, onSaved }: McpConnectionDialogProps) {
    const toast = useResponseToast()
    const [status, setStatus] = useState<Status>({ kind: 'loading' })
    const [draft, setDraft] = useState<GrantDraft>(() => draftFromConnection(connection))
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [saving, setSaving] = useState(false)

    useAbortableEffect(
        (signal) => {
            void getMcpConnection(connection.slug, signal).then((r) => {
                if (r.aborted) {
                    return
                }
                if (r.result && r.data) {
                    // The row in the table can be a moment old: the form
                    // starts from what the server holds now.
                    setDraft(draftFromConnection(r.data.connection))
                    setStatus({ kind: 'ready', form: r.data })
                    return
                }
                setStatus({ kind: 'failed', message: r.errors.join(', ') })
            })
        },
        [connection.slug],
    )

    const form = status.kind === 'ready' ? status.form : null
    const current = form?.connection ?? connection
    const keep = useMemo(
        () => (current.expires_at ? keepChoice(current.expires_at, formatDateTime) : undefined),
        [current.expires_at],
    )
    const knownSources = useMemo(
        () =>
            Object.fromEntries(
                current.scopes.flatMap((s) =>
                    s.kind === 'source' && s.object ? [[s.object.slug, s.object.name]] : [],
                ),
            ),
        [current.scopes],
    )
    const set = form?.sets.find((s) => s.name === draft.set) ?? form?.sets[0]
    const problem = !set ? '' : draft.name.trim() === '' ? 'Give the connection a name.' : draftProblem(draft, set)

    const save = async () => {
        if (!set) {
            return
        }
        setErrors({})
        setSaving(true)
        const response = await updateMcpConnection(connection.slug, grantFor(draft, set))
        setSaving(false)
        if (response.result && !response.validation.result) {
            setErrors({
                ...response.validation.fields,
                form: unshownRefusals(response.validation, GRANT_FIELDS).join(', '),
            })
            return
        }
        toast(response)
        if (response.result) {
            onSaved()
        }
    }

    return (
        <Dialog open onOpenChange={(next) => !next && onClose()} maxWidth="m" fullWidth qa="mcp-connection-dialog">
            <Dialog.Header caption={`MCP connection ${connection.name}`} />
            <Dialog.Body>
                <Flex direction="column" gap="spacing-5" className={styles.body}>
                    {status.kind === 'failed' && (
                        <Alert
                            theme="danger"
                            view="outlined"
                            title="Could not load the connection"
                            message={status.message}
                        />
                    )}
                    {status.kind === 'loading' && <GrantFieldsSkeleton />}
                    {form && (
                        <>
                            <GrantFields
                                sets={form.sets}
                                draft={draft}
                                setDraft={setDraft}
                                errors={errors}
                                onSetChange={() => setErrors({})}
                                defaultTtl={form.manage_default_ttl_seconds}
                                maxTtl={form.manage_max_ttl_seconds}
                                qa="mcp-connection"
                                keep={keep}
                                knownSources={knownSources}
                            />
                            <Alert
                                theme="info"
                                view="outlined"
                                message="The client keeps working. It has the new permissions with its next request."
                            />
                            {errors.form && <Text color="danger">{errors.form}</Text>}
                            {problem && (
                                <Text variant="body-1" color="secondary">
                                    {problem}
                                </Text>
                            )}
                        </>
                    )}
                </Flex>
            </Dialog.Body>
            <Dialog.Footer
                loading={saving}
                textButtonApply="Save"
                textButtonCancel="Cancel"
                onClickButtonApply={() => void save()}
                onClickButtonCancel={onClose}
                propsButtonApply={{ qa: 'mcp-connection-save', disabled: !form || problem !== '' }}
                propsButtonCancel={{ qa: 'mcp-connection-cancel' }}
            />
        </Dialog>
    )
}
