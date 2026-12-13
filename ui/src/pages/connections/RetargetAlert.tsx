import { Alert, Link } from '@gravity-ui/uikit'

import type { Connection, ConnectionData, SecretPatch } from '@/api/connections'
import { useAppConfig } from '@/app/BootstrapProvider'
import { changedDestination, restoreDestination, secretReentry } from './retarget'

const docsPath = '/concepts/connection/#a-new-destination-needs-the-secrets-again'

interface RetargetAlertProps {
    connection?: Connection
    data: ConnectionData
    onDataChange: (data: ConnectionData) => void
    secrets: SecretPatch
    onSecretsChange: (secrets: SecretPatch) => void
    /** The stored secrets this kind has, with the words for them. */
    keys: { key: string; label: string; clear: string }[]
    /** Extra sentence for a secret whose field is not on screen right now. */
    hidden?: Record<string, string>
    disabled?: boolean
}

function list(words: string[]): string {
    return words.length < 2 ? words.join('') : `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`
}

/*
 * The chip on each secret field says the same thing, but a chip is easy to
 * miss: this is the one place that states, above the fields, that the stored
 * credentials and the new address do not go together.
 */
export function RetargetAlert({
    connection,
    data,
    onDataChange,
    secrets,
    onSecretsChange,
    keys,
    hidden = {},
    disabled,
}: RetargetAlertProps) {
    const config = useAppConfig()
    if (!connection) {
        return null
    }
    const changed = changedDestination(connection.kind, connection.data, data)
    const states = keys.map((k) => ({ ...k, state: secretReentry(connection, data, secrets, k.key) }))
    const reenter = states.filter((s) => s.state === 'reenter')
    const carry = states.filter((s) => s.state === 'carry')
    if (changed.length === 0 || (reenter.length === 0 && carry.length === 0)) {
        return null
    }

    const restore = {
        text: 'Restore the address',
        handler: () => onDataChange(restoreDestination(connection.kind, connection.data, data)),
    }
    const title = `The address changed: ${list(changed)}`
    const docs = config.show_docs_url ? `${config.docs_url.replace(/\/+$/, '')}${docsPath}` : ''
    const more = (text: string) =>
        docs ? (
            <>
                {text}{' '}
                <Link href={docs} target="_blank" rel="noopener noreferrer">
                    How this works
                </Link>
            </>
        ) : (
            text
        )

    if (reenter.length > 0) {
        const names = list(reenter.map((s) => `the ${s.label}`))
        const notes = reenter.map((s) => hidden[s.key]).filter(Boolean)
        return (
            <Alert
                theme="danger"
                qa="connection-retarget-alert"
                view="filled"
                title={title}
                message={more(
                    [
                        `The stored ${list(reenter.map((s) => s.label))} will not be sent to the new address.`,
                        `Enter ${names} again, or clear ${reenter.length > 1 ? 'them' : 'it'}, before you save or test.`,
                        ...notes,
                        'To move a connection and keep its stored secrets, you need the retarget permission on it; of the built-in roles only tlsc-admin has it.',
                    ].join(' '),
                )}
                actions={
                    disabled
                        ? undefined
                        : [
                              restore,
                              ...reenter.map((s) => ({
                                  text: s.clear,
                                  handler: () => onSecretsChange({ ...secrets, [s.key]: '' }),
                              })),
                          ]
                }
            />
        )
    }

    return (
        <Alert
            theme="warning"
            qa="connection-retarget-alert"
            view="filled"
            title={title}
            message={more(
                `The stored ${list(carry.map((s) => s.label))} will be sent to the new address. You hold the retarget permission, so this is allowed; the save or test is recorded in the audit log.`,
            )}
            actions={disabled ? undefined : [restore]}
        />
    )
}
