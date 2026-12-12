import { useMemo, useState } from 'react'
import { Select } from '@gravity-ui/uikit'
import { ChevronDown } from '@gravity-ui/icons'

import type { Page } from '@/api/listing'
import { useRemoteSearch } from '@/app/useRemoteSearch'
import { KindBadge, KindIcon } from '@/pages/connections/KindIcon'
import { renderWithLoadMore } from './LoadMoreRow'
import styles from './CrumbSwitcher.module.css'

/** The least a record needs for the trail to draw it and route to it. */
export interface CrumbItem {
    slug: string
    name: string
    kind: string
}

interface CrumbSwitcherProps {
    current: CrumbItem
    /**
     * One page of the siblings matching what is typed in the filter, from
     * `offset` -- the server pages them, so the loader is asked again as the
     * filter changes and as the list is scrolled to its end, rather than the
     * whole list being fetched once and filtered here. Null for a failure.
     */
    load: (search: string, offset: number, signal: AbortSignal) => Promise<Page<CrumbItem> | null>
    onSelect: (item: CrumbItem) => void
    /** True while a pick is still loading -- picking again would just race it. */
    disabled?: boolean
    filterPlaceholder?: string
}

export { REMOTE_SEARCH_LIMIT as CRUMB_SWITCHER_LIMIT } from '@/app/useRemoteSearch'

/**
 * The last crumb, as a picker: the kind's logo, the record's name, and a list of
 * its siblings -- so moving between them is one click from where you already
 * are rather than a trip back to the list page.
 *
 * The first matches are fetched on first hover, not on mount. Most visits never
 * touch it, and the page has better uses for a request while it is loading the
 * record itself. What each page considers a sibling is its own business -- the
 * explorer offers only sources it can query, a detail page offers everything it
 * can read -- so the loader is supplied rather than assumed.
 */
export function CrumbSwitcher({ current, load, onSelect, disabled, filterPlaceholder }: CrumbSwitcherProps) {
    // Held off until the crumb is first approached or opened.
    const [wanted, setWanted] = useState(false)
    const search = useRemoteSearch(load, [load], (row) => row.slug, wanted)
    // The previous matches stay up while a new search is in flight; only the
    // very first fetch has nothing to show yet.
    const items = wanted && !(search.loading && search.items.length === 0) ? search.items : null

    /*
     * The current record seeds the list so the control has something to show
     * before the fetch lands -- Select renders nothing for a value with no
     * matching option.
     */
    const options = useMemo(() => {
        const rows = items ?? [current]
        return rows.map((row) => ({
            value: row.slug,
            content: row.name,
            data: { kind: row.kind, name: row.name },
        }))
    }, [items, current])

    return (
        <Select
            value={[current.slug]}
            options={items ? search.withMore(options) : options}
            onUpdate={(value) => {
                const next = value[0]
                if (!next || next === current.slug) {
                    return
                }
                // The whole row, not just the slug: the caller shows it in the
                // crumb immediately, before the record itself has loaded.
                const picked = search.find(next)
                if (picked) {
                    onSelect(picked)
                }
            }}
            onOpenChange={(open) => {
                if (open) {
                    setWanted(true)
                }
            }}
            disabled={disabled}
            {...search.selectProps}
            loading={!wanted || search.selectProps.loading}
            filterPlaceholder={filterPlaceholder ?? 'Search…'}
            popupWidth={280}
            renderOption={renderWithLoadMore(search, (option) => (
                <KindBadge kind={String(option.data?.kind)} label={String(option.data?.name)} />
            ))}
            renderControl={({ ref, triggerProps, disabled: isDisabled }) => (
                <span
                    {...triggerProps}
                    ref={ref as React.Ref<HTMLSpanElement>}
                    className={styles.trigger}
                    // renderControl owns the whole control, so the disabled
                    // state has to be drawn here -- Select only stops it opening.
                    aria-disabled={isDisabled || undefined}
                    // The crumb is a heading first and a control second, so the
                    // hint that it opens something appears on approach rather
                    // than sitting there permanently.
                    onMouseEnter={isDisabled ? undefined : () => setWanted(true)}
                >
                    <KindIcon kind={current.kind} size={14} />
                    {current.name}
                    <ChevronDown className={styles.chevron} />
                </span>
            )}
        />
    )
}
