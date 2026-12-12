import { getSelectOptionText, type SelectOptionProps } from '@gravity-ui/uikit'

/**
 * `getOptionText` for a Select whose options draw an element (a label with an
 * icon, a name with a slug): the text of such an option is its `text` field.
 *
 * The Select shows this text in its control, matches the filter against it and
 * finds an option by the first letters with it. Without it an option that is
 * not a plain string is known by its `value`, a slug, and UIKit says so in the
 * console. An option with no `text` keeps the default.
 */
export function optionText(option: SelectOptionProps): string {
    const text = (option as { text?: unknown }).text
    return typeof text === 'string' ? text : getSelectOptionText(option)
}
