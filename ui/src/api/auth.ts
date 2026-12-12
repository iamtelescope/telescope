import { http } from './http'
import { isUserWire, toUser, type User } from './types'

// "Not logged in" and "server unreachable" must not collapse into the same
// value: treating a transport failure as anonymity hard-redirects every open
// tab to /login during a server restart, losing the user's location.
export type AuthResult =
    | { status: 'authenticated'; user: User }
    | { status: 'anonymous' }
    | { status: 'unavailable'; errors: string[]; limited?: boolean }

export async function fetchCurrentUser(signal?: AbortSignal): Promise<AuthResult> {
    const response = await http.get<unknown>('/ui/v1/auth/whoami', signal)

    if (response.aborted) {
        return { status: 'unavailable', errors: [] }
    }

    // The server answers an unauthenticated whoami with 401, which the client
    // surfaces as a transport error. Anything else that failed to reach a
    // handler is an outage, not a logged-out user.
    if (response.transportError) {
        const unauthenticated = response.errors.some((e) => e.includes(' 401:'))
        return unauthenticated ? { status: 'anonymous' } : { status: 'unavailable', errors: response.errors }
    }

    // Over the API rate limit is not logged out: /login would refuse too.
    if (response.systemLimit) {
        return { status: 'unavailable', errors: [response.systemLimit.message], limited: true }
    }

    if (!response.result) {
        return { status: 'anonymous' }
    }

    if (!isUserWire(response.data)) {
        return { status: 'unavailable', errors: ['whoami returned an unexpected user payload'] }
    }

    return { status: 'authenticated', user: toUser(response.data) }
}
