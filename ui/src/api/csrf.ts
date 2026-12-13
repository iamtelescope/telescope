// The server sets csrftoken as a NON-HttpOnly cookie precisely so the SPA can
// read it here and echo it back in the X-CSRFToken header. See
// server/internal/auth/csrf.go -- do not assume this cookie is unreadable.
function getCookie(name: string): string | null {
    if (!document.cookie) {
        return null
    }
    for (const raw of document.cookie.split(';')) {
        const cookie = raw.trim()
        if (cookie.substring(0, name.length + 1) === `${name}=`) {
            const value = cookie.substring(name.length + 1)
            try {
                return decodeURIComponent(value)
            } catch {
                // Malformed percent-encoding: decodeURIComponent throws URIError.
                // Fall back to the raw value rather than taking down every
                // mutating request.
                return value
            }
        }
    }
    return null
}

declare global {
    interface Window {
        __TELESCOPE_CSRF_COOKIE__?: string
    }
}

// Over HTTPS the server names the cookie `__Host-csrftoken` (plus a suffix for
// a base path) and injects that name into index.html; see
// server/internal/web/ui/handler.go:injectCSRFCookie. The Vite dev server
// serves its own index.html over plain http, where the name stays `csrftoken`.
const CSRF_COOKIE = (typeof window !== 'undefined' && window.__TELESCOPE_CSRF_COOKIE__) || 'csrftoken'

export function getCSRFToken(): string | null {
    return getCookie(CSRF_COOKIE)
}
