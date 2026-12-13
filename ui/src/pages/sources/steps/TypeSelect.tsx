import { useMemo, useState } from 'react'
import { Button, Select } from '@gravity-ui/uikit'

import styles from './TypeSelect.module.css'

interface TypeSelectProps {
    value: string
    /** Types the target reported; the list is a suggestion, not a constraint. */
    options: readonly string[]
    onUpdate: (next: string) => void
    invalid?: boolean
}

/**
 * A type field that takes either a listed type or one typed by hand.
 *
 * Gravity ships no creatable/combobox control, and `filterable` alone only
 * filters the list -- it does not let the typed text become the value, which is
 * what the "Select or type…" placeholder had been promising. Two public hooks
 * close the gap:
 *
 *   - `renderEmptyOptions` fires when the filter matches nothing, which is
 *     exactly when the user is typing something the list does not have, and it
 *     is handed that text. It offers it as the value.
 *   - `open` is controlled, so committing from inside the popup can close it;
 *     the popup has no idea a click in its empty state was a selection.
 *
 * A value that came from elsewhere (a target reporting a type this list has
 * never heard of, or an earlier hand-typed one) is prepended to the options, or
 * Select would have a value it cannot render.
 */
export function TypeSelect({ value, options, onUpdate, invalid }: TypeSelectProps) {
    const [open, setOpen] = useState(false)

    const items = useMemo(() => {
        const all = value && !options.includes(value) ? [value, ...options] : options
        return all.map((type) => ({ value: type, content: type }))
    }, [options, value])

    const commit = (next: string) => {
        const trimmed = next.trim()
        if (!trimmed) {
            return
        }
        onUpdate(trimmed)
        setOpen(false)
    }

    return (
        <Select
            value={value ? [value] : []}
            onUpdate={(v) => onUpdate(v[0] ?? '')}
            options={items}
            open={open}
            onOpenChange={setOpen}
            filterable
            hasClear
            width="max"
            placeholder="Select or type…"
            validationState={invalid ? 'invalid' : undefined}
            renderEmptyOptions={({ filter }) =>
                filter.trim() ? (
                    <Button view="flat" width="max" onClick={() => commit(filter)} className={styles.custom}>
                        Use “{filter.trim()}”
                    </Button>
                ) : (
                    <div className={styles.empty}>Nothing found</div>
                )
            }
        />
    )
}
