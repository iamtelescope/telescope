import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Alert, Button, Card, ClipboardButton, Flex, Text, TextInput } from '@gravity-ui/uikit'
import { Check, Persons, Xmark } from '@gravity-ui/icons'

import { createUser, USERNAME_MAX } from '@/api/rbac'
import { useResponseToast } from '@/app/useResponseToast'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { Page } from '@/components/layout/Page'

/**
 * No password field: the server issues a one-time invite code instead of
 * ever having this admin (or anyone else) set one. See CreateInvited,
 * server/internal/domain/users/service.go, and the login-form discussion
 * that shaped it -- the new user's own first login is what sets their real
 * password, by submitting this code through the ordinary password field.
 *
 * The result view mirrors ApiKeysSettings' "shown once" token display: same
 * problem (a bearer secret the server can never return again), same answer
 * (a readonly field, a copy button, a warning that this is the only chance).
 */
export function RbacUserNew() {
    const navigate = useNavigate()
    const toast = useResponseToast()

    const [username, setUsername] = useState('')
    const [firstName, setFirstName] = useState('')
    const [lastName, setLastName] = useState('')
    const [usernameError, setUsernameError] = useState('')
    const [submitting, setSubmitting] = useState(false)

    const [createdUsername, setCreatedUsername] = useState('')
    const [inviteCode, setInviteCode] = useState('')

    const handleSubmit = async (event?: FormEvent) => {
        event?.preventDefault()
        setUsernameError('')

        if (username.trim().length > USERNAME_MAX) {
            setUsernameError(`Username must be ${USERNAME_MAX} characters or fewer.`)
            return
        }

        setSubmitting(true)
        const response = await createUser({
            username: username.trim(),
            first_name: firstName.trim(),
            last_name: lastName.trim(),
        })
        setSubmitting(false)

        // A validation failure comes back with result:true, so it must be
        // checked before treating the response as a success.
        if (response.result && !response.validation.result) {
            setUsernameError(response.validation.fields.username ?? '')
            toast(response, ['username'])
            return
        }

        toast(response)
        if (response.result && response.data) {
            setCreatedUsername(response.data.username)
            setInviteCode(response.data.invite_code)
        }
    }

    if (inviteCode) {
        return (
            <Page crumbs={[{ text: 'Users', href: '/rbac/users', icon: Persons }, { text: 'New user' }]}>
                <Card view="outlined" style={{ maxWidth: 640, padding: 'var(--g-spacing-6)' }}>
                    <Flex direction="column" gap="spacing-4">
                        <Text variant="body-1">
                            Created <b>{createdUsername}</b>. Give them this invite code out of band (chat, in person) —
                            not by email, and never as a link.
                        </Text>
                        <Alert
                            theme="warning"
                            message="Copy this code now — it is stored hashed and cannot be shown again. It's entered in the password field on the login page and walks them to setting their own password, which nobody else ever sees."
                        />
                        <Flex gap="spacing-2" alignItems="center">
                            <TextInput value={inviteCode} readOnly qa="new-user-invite-code" />
                            <ClipboardButton text={inviteCode} size="l" />
                        </Flex>
                        <Flex justifyContent="flex-end">
                            <Button view="action" onClick={() => navigate('/rbac/users')}>
                                Done
                            </Button>
                        </Flex>
                    </Flex>
                </Card>
            </Page>
        )
    }

    return (
        <Page crumbs={[{ text: 'Users', href: '/rbac/users', icon: Persons }, { text: 'New user' }]}>
            <Card view="outlined" style={{ maxWidth: 640, padding: 'var(--g-spacing-6)' }}>
                <form onSubmit={handleSubmit}>
                    <Flex direction="column" gap="spacing-5">
                        <FormField label="Username" error={usernameError} required>
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={username}
                                    onUpdate={setUsername}
                                    validationState={usernameError ? 'invalid' : undefined}
                                    note={`${USERNAME_MAX} characters max`}
                                    autoFocus
                                />
                            )}
                        </FormField>
                        <FormField label="First name">
                            {(id) => <TextInput id={id} value={firstName} onUpdate={setFirstName} />}
                        </FormField>
                        <FormField label="Last name">
                            {(id) => <TextInput id={id} value={lastName} onUpdate={setLastName} />}
                        </FormField>
                        <Flex justifyContent="flex-end" gap="spacing-2">
                            <Button view="outlined" onClick={() => navigate('/rbac/users')}>
                                <Button.Icon side="start">
                                    <Xmark />
                                </Button.Icon>
                                Cancel
                            </Button>
                            <SubmitButton
                                view="action"
                                type="submit"
                                loading={submitting}
                                icon={<Check />}
                                qa="new-user-submit"
                            >
                                Create
                            </SubmitButton>
                        </Flex>
                    </Flex>
                </form>
            </Card>
        </Page>
    )
}
