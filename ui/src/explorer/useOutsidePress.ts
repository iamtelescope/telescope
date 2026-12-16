import { useEffect, useRef } from 'react'

/**
 * Closes a drawer on a press outside of it. The drawers here have no veil, so
 * presses reach the page underneath. `ignore` names what handles its own click:
 * closing on those too would fight the handler, and the drawer would flicker.
 *
 * mousedown rather than click: the click that OPENED the drawer has already
 * finished dispatching by the time this effect attaches, so the drawer cannot
 * close itself on the very interaction that opened it.
 */
export function useOutsidePress(open: boolean, ignore: string, onClose: () => void) {
    const close = useRef(onClose)
    close.current = onClose
    useEffect(() => {
        if (!open) {
            return
        }
        const onMouseDown = (event: MouseEvent) => {
            const target = event.target as Element | null
            if (target?.closest && !target.closest('.g-drawer') && !target.closest(ignore)) {
                close.current()
            }
        }
        document.addEventListener('mousedown', onMouseDown)
        return () => document.removeEventListener('mousedown', onMouseDown)
    }, [open, ignore])
}
