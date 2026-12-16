import type { Validation } from './http'

/** One refused field as a sentence; the server does not always name the field in the message. */
export function fieldMessage(field: string, message: string): string {
    return message.toLowerCase().includes(field.toLowerCase()) ? message : `${field}: ${message}`
}

/**
 * The messages of a refused save that the form does not show on a control:
 * every one without a field, and every field outside `shown`. Such a message
 * has to be said somewhere, or the form looks like it did nothing.
 *
 * An empty refusal still gives one message.
 */
export function unshownRefusals(validation: Validation, shown: readonly string[] = []): string[] {
    if (validation.result) {
        return []
    }
    const fields = Object.entries(validation.fields)
    const out = [
        ...validation.non_field,
        ...fields.filter(([field]) => !shown.includes(field)).map(([field, message]) => fieldMessage(field, message)),
    ]
    return out.length === 0 && fields.length === 0 ? ['The server refused the request and gave no reason'] : out
}
