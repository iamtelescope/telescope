import { Button, Flex, Label, PasswordInput, Text, TextArea, TextInput } from '@gravity-ui/uikit'

import type { SecretPatch } from '@/api/connections'
import { FormField } from '@/components/form/FormField'
import type { SecretReentry } from './retarget'
import styles from './SecretField.module.css'

interface SecretFieldProps {
    label: string
    /** Server-side secret key, e.g. 'password'. */
    name: string
    secrets: SecretPatch
    onSecretsChange: (secrets: SecretPatch) => void
    /** From the presence map: a value is stored (but never readable). */
    stored: boolean
    /** From the presence map: stored value cannot be decrypted. */
    unreadable: boolean
    error?: string
    /**
     * `password` masks with a reveal toggle, `textarea` is for pasted
     * documents, `text` is plain and visible -- used when the stored value is
     * a pointer rather than a credential (a kubeconfig path on the server).
     */
    control?: 'password' | 'textarea' | 'text'
    placeholder?: string
    /** Replaces the derived status text, for kinds with extra rules. */
    statusOverride?: {
        text: string
        theme: 'info' | 'danger' | 'warning' | 'normal' | 'unknown'
        /** Prose shown beside the chip; wraps, where the chip does not. */
        hint?: string
    }
    /**
     * Set false when the stored value has been invalidated by another field, so
     * the escape hatch back to it is not offered -- keeping it would save a
     * value the server can no longer interpret.
     */
    allowKeepStored?: boolean
    /**
     * Set false where clearing makes no sense (a kubeconfig is required), so
     * the "Clear" button is not offered.
     */
    clearable?: boolean
    /** The connection's destination changed: see `secretReentry`. */
    reentry?: SecretReentry
    required?: boolean
    disabled?: boolean
}

/**
 * The single control for every write-only secret.
 *
 * "Touched" is tracked by the KEY'S PRESENCE in the patch, not by its value.
 * That is the whole point: a field bound to a plain string would send '' for an
 * untouched secret on every save and silently wipe the stored credential. Here
 * an untouched key is simply absent from the patch and the server keeps what it
 * has.
 *
 * Clearing is its own action, never an empty input: erasing what was typed
 * returns the field to "keep the stored value", and only the Clear button puts
 * '' in the patch. Otherwise a field emptied by accident -- or to type the
 * value again after the address changed -- would wipe the credential.
 */
export function SecretField({
    label,
    name,
    secrets,
    onSecretsChange,
    stored,
    unreadable,
    error,
    control = 'password',
    placeholder,
    statusOverride,
    allowKeepStored = true,
    clearable = true,
    reentry = 'none',
    required,
    disabled,
}: SecretFieldProps) {
    const touched = Object.prototype.hasOwnProperty.call(secrets, name)
    const value = touched ? (secrets[name] ?? '') : ''
    const hasStored = stored || unreadable

    const keepStored = () => {
        const next = { ...secrets }
        delete next[name]
        onSecretsChange(next)
    }

    const update = (next: string) => (next === '' ? keepStored() : onSecretsChange({ ...secrets, [name]: next }))

    const clearStored = () => onSecretsChange({ ...secrets, [name]: '' })

    /*
     * The chip carries the STATE and nothing else; anything explanatory goes in
     * `hint`. Gravity labels are nowrap-with-ellipsis, so a sentence in one
     * cannot shrink to its column -- in the narrow half of a paired row it
     * pushed straight out of the card.
     */
    const status = (): { text: string; theme: 'info' | 'danger' | 'warning' | 'normal' | 'unknown'; hint?: string } => {
        if (touched) {
            if (value) {
                return stored ? { text: 'Will be replaced', theme: 'info' } : { text: 'Will be set', theme: 'info' }
            }
            // Only meaningful against something already stored. An empty field
            // on a connection with no secret is simply not set -- announcing a
            // "clear" for a value that does not exist is noise.
            return hasStored ? { text: 'Will be cleared', theme: 'danger' } : { text: 'Not set', theme: 'unknown' }
        }
        if (reentry === 'reenter') {
            return {
                text: 'Enter again',
                theme: 'danger',
                hint: 'The address changed, so the stored value will not be sent there. Enter it again or clear it.',
            }
        }
        if (reentry === 'carry') {
            return {
                text: 'Configured',
                theme: 'warning',
                hint: 'The address changed. The stored value will be sent to the new address.',
            }
        }
        if (unreadable) {
            return {
                text: 'Unreadable',
                theme: 'warning',
                hint: 'Stored value cannot be read — re-enter it to repair.',
            }
        }
        return stored
            ? { text: 'Configured', theme: 'normal', hint: 'Leave blank to keep the current value.' }
            : { text: 'Not set', theme: 'unknown' }
    }

    const state = statusOverride ?? status()

    const masked = stored && !touched ? '••••••••' : undefined
    const common = {
        value,
        onUpdate: update,
        disabled,
        validationState: error ? ('invalid' as const) : undefined,
        placeholder: placeholder ?? masked,
    }

    return (
        <FormField label={label} error={error} required={required || reentry === 'reenter'}>
            {(id) => (
                <Flex direction="column" gap="spacing-1">
                    {control === 'textarea' && <TextArea id={id} rows={6} {...common} />}
                    {control === 'text' && <TextInput id={id} {...common} />}
                    {control === 'password' && (
                        <PasswordInput
                            id={id}
                            {...common}
                            // Reveal helps when typing a credential by hand;
                            // copy does not -- there is nothing worth copying
                            // out of a write-only field.
                            hideCopyButton
                        />
                    )}
                    <Flex gap="spacing-2" alignItems="center" wrap className={styles.status}>
                        <Label theme={state.theme} size="xs">
                            {state.text}
                        </Label>
                        {state.hint && (
                            <Text variant="caption-2" color="secondary" className={styles.hint}>
                                {state.hint}
                            </Text>
                        )}
                        {touched && hasStored && allowKeepStored && (
                            <Button view="flat" size="s" onClick={keepStored} disabled={disabled}>
                                Keep stored value
                            </Button>
                        )}
                        {!touched && hasStored && clearable && (
                            <Button view="flat" size="s" onClick={clearStored} disabled={disabled}>
                                Clear
                            </Button>
                        )}
                    </Flex>
                </Flex>
            )}
        </FormField>
    )
}

export { type SecretFieldProps }
