import { useState, type FormEvent } from 'react'
import { Button, Card, Flex, TextInput } from '@gravity-ui/uikit'
import { Check, Xmark } from '@gravity-ui/icons'

import { GROUP_NAME_MAX } from '@/api/rbac'
import type { UIResponse } from '@/api/http'
import { slugError, slugify } from '@/api/slug'
import { useResponseToast } from '@/app/useResponseToast'
import { SubmitButton } from '@/components/common/SubmitButton'
import { FormField } from '@/components/form/FormField'
import { usePageLoading } from '@/components/layout/Page'

interface GroupFormProps {
    /** Present when renaming: the slug is shown, fixed. */
    initialSlug?: string
    initialName?: string
    submitText: string
    onSubmit: (input: { slug: string; name: string }) => Promise<UIResponse<unknown>>
    onSuccess: (response: UIResponse<unknown>) => void
    onCancel: () => void
}

// Shared by create and rename. Validation comes back on validation.fields and
// is shown on the field, never as a toast.
export function GroupForm({
    initialSlug,
    initialName = '',
    submitText,
    onSubmit,
    onSuccess,
    onCancel,
}: GroupFormProps) {
    const toast = useResponseToast()
    const editing = initialSlug !== undefined
    const [name, setName] = useState(initialName)
    const [slug, setSlug] = useState(initialSlug ?? '')
    // An untouched slug follows the name; the first manual edit latches it.
    const [slugTouched, setSlugTouched] = useState(editing)
    const [errors, setErrors] = useState<Record<string, string>>({})
    const [submitting, setSubmitting] = useState(false)

    // The save is a page-level thing happening, so the breadcrumb loader says so
    // too -- the button alone is easy to miss when the cursor is on it.
    usePageLoading(submitting)

    const changeName = (next: string) => {
        setName(next)
        if (!slugTouched) {
            setSlug(slugify(next))
        }
    }

    const formatError = editing ? '' : slugError(slug)

    const handleSubmit = async (event?: FormEvent) => {
        event?.preventDefault()
        setErrors({})

        // Checked client-side so an over-long name never reaches a server that
        // would accept it on create but reject it on every later rename.
        if (name.trim().length > GROUP_NAME_MAX) {
            setErrors({ name: `Name must be ${GROUP_NAME_MAX} characters or fewer.` })
            return
        }
        if (formatError) {
            return
        }

        setSubmitting(true)
        const response = await onSubmit({ slug: slug.trim(), name: name.trim() })
        setSubmitting(false)

        // A validation failure comes back with result:true, so check it before
        // treating the response as a success.
        if (response.result && !response.validation.result) {
            const fields = { ...response.validation.fields }
            if (!fields.name && !fields.slug && response.validation.non_field.length > 0) {
                fields.name = response.validation.non_field.join(', ')
            }
            setErrors(fields)
            return
        }

        toast(response)
        if (response.result) {
            onSuccess(response)
        }
    }

    return (
        <Card view="outlined" style={{ maxWidth: 640, padding: 'var(--g-spacing-6)' }}>
            <form onSubmit={handleSubmit}>
                <Flex direction="column" gap="spacing-5">
                    <FormField label="Name" error={errors.name} required qa="group-name">
                        {(id) => (
                            <TextInput
                                id={id}
                                value={name}
                                onUpdate={changeName}
                                validationState={errors.name ? 'invalid' : undefined}
                                note={`${GROUP_NAME_MAX} characters max`}
                                autoFocus
                            />
                        )}
                    </FormField>
                    <FormField label="Slug" error={errors.slug ?? formatError} qa="group-slug">
                        {(id) => (
                            <TextInput
                                id={id}
                                value={slug}
                                onUpdate={(next) => {
                                    setSlugTouched(true)
                                    setSlug(next)
                                }}
                                disabled={editing}
                                validationState={errors.slug || formatError ? 'invalid' : undefined}
                                note={
                                    editing
                                        ? 'The slug is this group’s address and cannot be changed.'
                                        : 'The group’s address and what roles and config refer to it by; it cannot be changed later. Left empty, one is made from the name.'
                                }
                            />
                        )}
                    </FormField>
                    <Flex justifyContent="flex-end" gap="spacing-2">
                        <Button view="outlined" onClick={onCancel}>
                            <Button.Icon side="start">
                                <Xmark />
                            </Button.Icon>
                            Cancel
                        </Button>
                        <SubmitButton view="action" type="submit" loading={submitting} icon={<Check />}>
                            {submitText}
                        </SubmitButton>
                    </Flex>
                </Flex>
            </form>
        </Card>
    )
}
