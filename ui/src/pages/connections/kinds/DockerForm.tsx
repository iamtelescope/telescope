import { Flex, TextInput } from '@gravity-ui/uikit'

import { FormField } from '@/components/form/FormField'
import type { KindFormProps } from './types'

export function dockerDefaults(): Record<string, unknown> {
    return { address: 'unix:///var/run/docker.sock' }
}

// Docker has no secrets at all (secretKeysByKind["docker"] is empty), so this
// form never renders a SecretField.
export function DockerForm({ data, onDataChange, errors, disabled }: KindFormProps) {
    return (
        <Flex direction="column" gap="spacing-5">
            <FormField label="Address" error={errors.address} required>
                {(id) => (
                    <TextInput
                        id={id}
                        value={String(data.address ?? '')}
                        onUpdate={(v) => onDataChange({ ...data, address: v })}
                        disabled={disabled}
                        validationState={errors.address ? 'invalid' : undefined}
                        placeholder="unix:///var/run/docker.sock or tcp://host:2375"
                    />
                )}
            </FormField>
        </Flex>
    )
}
