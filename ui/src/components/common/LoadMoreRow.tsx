import { useCallback, useEffect, useRef, type ReactElement } from 'react'
import { Flex, Loader, type SelectOptionProps, type SelectRenderOption } from '@gravity-ui/uikit'

import { LOAD_MORE_VALUE, type RemoteSearch } from '@/app/useRemoteSearch'

interface LoadMoreRowProps {
    /** Called when the row scrolls into view -- the cue for the next page. */
    onVisible: () => void
    /**
     * Changes when a page lands. If the row is still in view afterwards -- the
     * page was shorter than the list's window -- it asks again, since the
     * observer only reports changes in visibility, not that it is still visible.
     */
    generation: number
}

/**
 * The last row of a scroll-to-load list: a spinner that fetches more when it
 * shows.
 *
 * Its own rather than Gravity Select's `onLoadMore`, which never fired: that
 * loading row reads its element from a ref during render, which is still null
 * the first time and is not rendered again, so it never starts observing.
 * A callback ref observes the node the moment it exists.
 */
export function LoadMoreRow({ onVisible, generation }: LoadMoreRowProps) {
    const onVisibleRef = useRef(onVisible)
    onVisibleRef.current = onVisible
    const visible = useRef(false)
    const observer = useRef<IntersectionObserver | null>(null)

    const ref = useCallback((node: HTMLDivElement | null) => {
        observer.current?.disconnect()
        observer.current = null
        if (!node) {
            return
        }
        observer.current = new IntersectionObserver((entries) => {
            visible.current = entries.some((entry) => entry.isIntersecting)
            if (visible.current) {
                onVisibleRef.current()
            }
        })
        observer.current.observe(node)
    }, [])

    useEffect(() => () => observer.current?.disconnect(), [])

    useEffect(() => {
        if (visible.current) {
            onVisibleRef.current()
        }
    }, [generation])

    return (
        <Flex ref={ref} justifyContent="center" width="100%" qa="load-more">
            <Loader size="s" />
        </Flex>
    )
}

/**
 * A Select `renderOption` that draws the load-more row for the option
 * `RemoteSearch.withMore` appended, and everything else as `render` would --
 * or as plain text when there is no `render`.
 */
export function renderWithLoadMore<T, D = unknown>(
    search: RemoteSearch<T>,
    render?: SelectRenderOption<D>,
): SelectRenderOption<D> {
    return (option: SelectOptionProps<D>, params): ReactElement => {
        if (option.value === LOAD_MORE_VALUE) {
            return <LoadMoreRow onVisible={search.loadMore} generation={search.items.length} />
        }
        return render ? render(option, params) : <>{option.content ?? option.value}</>
    }
}
