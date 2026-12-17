/*
 * The keys of the scope popup. Tab goes round the search inputs and nothing
 * else, the arrows walk from a search input down its values, and Enter runs the
 * query. Space is the checkbox's own.
 */

const SEARCH = 'input:not([type="checkbox"])'
/** On each row the arrows stop at. */
export const SCOPE_ITEM = 'data-scope-item'

const visible = (element: HTMLElement | null): element is HTMLElement =>
    element !== null && element.offsetParent !== null

const searchOf = (section: Element | null) => section?.querySelector<HTMLInputElement>(SEARCH) ?? null

function focusSearch(input: HTMLInputElement | null) {
    input?.focus()
    input?.select()
}

/** The search input of one field: the named one, or the first of the panel. */
export function focusScopeField(panel: HTMLElement | null, column?: string) {
    const sections = [...(panel?.querySelectorAll<HTMLElement>('section') ?? [])]
    focusSearch(searchOf(sections.find((section) => section.dataset.column === column) ?? sections[0] ?? null))
}

export interface ScopeKey {
    key: string
    shiftKey: boolean
    target: EventTarget
    currentTarget: HTMLElement
    preventDefault: () => void
}

export function handleScopeKey(event: ScopeKey, onApply: () => void) {
    const panel = event.currentTarget
    const target = event.target as HTMLElement
    const section = target.closest('section')

    if (event.key === 'Tab') {
        const inputs = [...panel.querySelectorAll('section')].map(searchOf).filter(visible)
        if (inputs.length === 0) {
            return
        }
        event.preventDefault()
        const step = event.shiftKey ? -1 : 1
        const at = inputs.findIndex((input) => section?.contains(input))
        focusSearch(inputs[(Math.max(at, 0) + step + inputs.length) % inputs.length] as HTMLInputElement)
        return
    }

    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
        const items = [...(section?.querySelectorAll<HTMLElement>(`[${SCOPE_ITEM}]`) ?? [])]
        const stops = [searchOf(section), ...items.map((item) => item.querySelector('input') ?? item)].filter(visible)
        if (stops.length === 0) {
            return
        }
        event.preventDefault()
        const at = stops.indexOf(target)
        const next = at < 0 ? 0 : at + (event.key === 'ArrowDown' ? 1 : -1)
        stops[Math.min(Math.max(next, 0), stops.length - 1)].focus()
        return
    }

    if (event.key === 'Enter') {
        const onValue = target.matches('input[type="checkbox"]') && target.closest(`[${SCOPE_ITEM}]`) !== null
        const onEmptySearch = target.matches(SEARCH) && (target as HTMLInputElement).value.trim() === ''
        if (onValue || onEmptySearch) {
            event.preventDefault()
            onApply()
        }
    }
}
