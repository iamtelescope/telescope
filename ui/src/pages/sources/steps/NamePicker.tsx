import { useMemo } from 'react'
import { Flex, Select, Text, TextInput } from '@gravity-ui/uikit'

import type { UIResponse } from '@/api/http'
import type { Page } from '@/api/listing'
import { REMOTE_SEARCH_LIMIT, useRemoteSearch } from '@/app/useRemoteSearch'
import { renderWithLoadMore } from '@/components/common/LoadMoreRow'

interface NamePickerProps {
    id: string
    qa: string
    value: string
    onChange: (value: string) => void
    invalid: boolean
    /** The names, a page at a time; `null` while there is nothing to ask yet. */
    load:
        | ((
              params: { q: string; offset: number; limit: number },
              signal: AbortSignal,
          ) => Promise<UIResponse<Page<string>>>)
        | null
    /** What the list depends on -- a change starts it over. */
    deps: unknown[]
    /** "databases", "tables": for the placeholder and the fallback note. */
    noun: string
    /** Why there is nothing to ask yet, shown while `load` is null. */
    waiting: string
}

/**
 * A database or table name, picked from what the connection lists. Anything
 * typed can still be taken as it is -- a table made after the list was read,
 * or one the connection user may query but not list -- and when the list
 * cannot be read at all the field is a plain text input.
 */
export function NamePicker({ id, qa, value, onChange, invalid, load, deps, noun, waiting }: NamePickerProps) {
    const search = useRemoteSearch<string>(
        async (q, offset, signal) => {
            if (!load) {
                return { items: [], total: 0 }
            }
            const r = await load({ q, offset, limit: REMOTE_SEARCH_LIMIT }, signal)
            return r.result && r.data && r.validation?.result !== false ? r.data : null
        },
        deps,
        (name) => name,
        load !== null,
    )

    const options = useMemo(() => {
        const names = [...search.items]
        if (value && !names.includes(value)) {
            names.unshift(value)
        }
        const typed = search.filter.trim()
        const rows = names.map((name) => ({ value: name, content: name }))
        if (typed && !names.includes(typed)) {
            rows.unshift({ value: typed, content: `Use "${typed}"` })
        }
        return rows
    }, [search.items, search.filter, value])

    if (load !== null && search.failed && !search.loading && search.items.length === 0) {
        return (
            <Flex direction="column" gap="spacing-1">
                <TextInput
                    id={id}
                    qa={qa}
                    value={value}
                    onUpdate={onChange}
                    validationState={invalid ? 'invalid' : undefined}
                />
                <Text variant="body-1" color="secondary">
                    The connection could not list its {noun}: type the name.
                </Text>
            </Flex>
        )
    }

    return (
        <Select
            id={id}
            qa={qa}
            value={value ? [value] : []}
            onUpdate={(v) => onChange(v[0] ?? '')}
            options={search.withMore(options)}
            {...search.selectProps}
            loading={load !== null && search.loading}
            disabled={load === null && !value}
            placeholder={load === null ? waiting : `Select or type…`}
            filterPlaceholder={`Search ${noun} or type a name…`}
            width="max"
            validationState={invalid ? 'invalid' : undefined}
            renderOption={renderWithLoadMore(search)}
        />
    )
}
