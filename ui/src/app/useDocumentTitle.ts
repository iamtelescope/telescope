import { useEffect } from 'react'

const APP_NAME = 'Telescope'

// Sets the browser tab title for the current page. Driven from the Page frame
// so every page gets one without opting in, and restored on unmount so a route
// that renders outside Page never inherits a stale title.
export function useDocumentTitle(title?: string) {
    useEffect(() => {
        const previous = document.title
        document.title = title ? `${title} · ${APP_NAME}` : APP_NAME
        return () => {
            document.title = previous
        }
    }, [title])
}
