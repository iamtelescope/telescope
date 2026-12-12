import { Flex, Text, TextArea, TextInput } from '@gravity-ui/uikit'

import { FormField } from '@/components/form/FormField'
import type { SourceDraft } from '../sourceDraft'
import type { StepErrors } from './types'

interface NamingStepProps {
    draft: SourceDraft
    onChange: (patch: Partial<SourceDraft>) => void
    errors: StepErrors
    /** The slug is the source's URL, so it is fixed once created. */
    editing: boolean
}

export function NamingStep({ draft, onChange, errors, editing }: NamingStepProps) {
    return (
        <Flex direction="column" gap="spacing-5">
            <FormField label="Name" error={errors.name} required>
                {(id) => (
                    <TextInput
                        id={id}
                        value={draft.name}
                        onUpdate={(v) => onChange({ name: v })}
                        validationState={errors.name ? 'invalid' : undefined}
                        autoFocus
                    />
                )}
            </FormField>

            <Flex direction="column" gap="spacing-1">
                <FormField label="Slug" error={errors.slug}>
                    {(id) => (
                        <TextInput
                            id={id}
                            value={draft.slug}
                            onUpdate={(v) => onChange({ slug: v })}
                            validationState={errors.slug ? 'invalid' : undefined}
                            disabled={editing}
                            placeholder="my-source-name"
                        />
                    )}
                </FormField>
                <Text variant="body-1" color="secondary">
                    {editing
                        ? 'The slug is this source’s address and cannot be changed after creation.'
                        : 'Lowercase letters, digits and hyphens, starting with a letter. This becomes the source’s address and cannot be changed later. Left empty, one is made from the name.'}
                </Text>
            </Flex>

            <FormField label="Description" error={errors.description}>
                {(id) => (
                    <TextArea
                        id={id}
                        value={draft.description}
                        onUpdate={(v) => onChange({ description: v })}
                        rows={3}
                    />
                )}
            </FormField>
        </Flex>
    )
}
