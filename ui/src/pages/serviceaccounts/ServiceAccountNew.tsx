import { useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Card, Flex, TextArea, TextInput } from '@gravity-ui/uikit'
import { Check, FaceRobot, Xmark } from '@gravity-ui/icons'

import { createServiceAccount } from '@/api/serviceAccounts'
import { slugError, SLUG_HINT } from '@/api/slug'
import { useResponseToast } from '@/app/useResponseToast'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { Page } from '@/components/layout/Page'

/**
 * A service account starts with a slug, an optional description and its creator
 * as owner. Roles, groups and tokens come afterwards, from its own page.
 */
export function ServiceAccountNew() {
    const navigate = useNavigate()
    const toast = useResponseToast()
    const [slug, setSlug] = useState('')
    const [description, setDescription] = useState('')
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [submitting, setSubmitting] = useState(false)

    const handleSubmit = async (event?: FormEvent) => {
        event?.preventDefault()
        setErrors({})
        setSubmitting(true)
        const response = await createServiceAccount({ slug: slug.trim(), description: description.trim() })
        setSubmitting(false)
        // A validation failure comes back with result:true, so it must be
        // checked before treating the response as a success.
        if (response.result && !response.validation.result) {
            setErrors(response.validation.fields)
            toast(response, ['slug', 'description'])
            return
        }
        toast(response)
        if (response.result && response.data) {
            navigate(`/service-accounts/${response.data.slug}?tab=tokens`)
        }
    }

    const crumbs = [
        { text: 'Service accounts', href: '/service-accounts', icon: FaceRobot },
        { text: 'New service account' },
    ]

    return (
        <Page crumbs={crumbs}>
            <Card view="outlined" style={{ maxWidth: 640, padding: 'var(--g-spacing-6)' }}>
                <form onSubmit={handleSubmit}>
                    <Flex direction="column" gap="spacing-5">
                        <FormField
                            label="Slug"
                            error={errors.slug ?? slugError(slug)}
                            required
                            qa="service-account-slug"
                        >
                            {(id) => (
                                <TextInput
                                    id={id}
                                    value={slug}
                                    onUpdate={setSlug}
                                    validationState={errors.slug || slugError(slug) ? 'invalid' : undefined}
                                    note={`${SLUG_HINT}. The account's address; it cannot be changed later.`}
                                    autoFocus
                                />
                            )}
                        </FormField>
                        <FormField label="Description" error={errors.description} qa="service-account-description">
                            {(id) => (
                                <TextArea
                                    id={id}
                                    value={description}
                                    onUpdate={setDescription}
                                    validationState={errors.description ? 'invalid' : undefined}
                                    minRows={3}
                                />
                            )}
                        </FormField>
                        <Flex justifyContent="flex-end" gap="spacing-2">
                            <Button view="outlined" onClick={() => navigate('/service-accounts')}>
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
                                qa="service-account-submit"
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
