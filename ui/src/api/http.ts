import { withBase } from '@/app/basePath'

import { getCSRFToken } from './csrf'
import { ignoreManagerHeader, managedGate, managerOf } from './managed'
import { systemLimitGate, systemLimitOf, type SystemLimitRefusal } from './systemLimit'

// server/internal/response/response.go:Validation. `fields` and `columns` are
// map[string]string on the wire -- ONE message per field, not an array. They
// carry identical content; prefer `fields`.
//
// A validation failure is NOT an error response: the envelope still has
// result:true, and only validation.result goes false. Render these inline on
// the field, never as an error toast.
export interface Validation {
    result: boolean
    fields: Record<string, string>
    columns: Record<string, string>
    non_field: string[]
}

export const emptyValidation: Validation = {
    result: true,
    fields: {},
    columns: {},
    non_field: [],
}

export interface UIResponse<T = unknown> {
    result: boolean
    data?: T
    errors: string[]
    messages: string[]
    validation: Validation
    // True when the caller's AbortSignal fired, or when the person declined to
    // change an object that another tool manages. Callers must check this
    // before rendering an error: an aborted request is not a failure, and
    // without the flag it is indistinguishable from a failure with no message.
    aborted?: boolean
    // True when the request never reached a handler (network down, proxy error,
    // non-2xx). Distinct from an application error, which arrives as HTTP 200
    // with result:false. Callers that must not confuse "server unreachable"
    // with "server said no" branch on this.
    transportError?: boolean
    // Set when the server refused the request because the caller is over a
    // system guardrail. The notice is already on the screen by the time the
    // caller sees this: do not toast `errors` again.
    systemLimit?: SystemLimitRefusal
}

type Method = 'GET' | 'POST' | 'PATCH' | 'DELETE'

const MUTATING: Method[] = ['POST', 'PATCH', 'DELETE']

function failure<T>(message: string): UIResponse<T> {
    return { result: false, errors: [message], messages: [], validation: emptyValidation, transportError: true }
}

function appFailure<T>(message: string): UIResponse<T> {
    return { result: false, errors: [message], messages: [], validation: emptyValidation }
}

function aborted<T>(): UIResponse<T> {
    return { result: false, errors: [], messages: [], validation: emptyValidation, aborted: true }
}

// Telescope's /ui/v1 handlers answer application and infrastructure errors with
// HTTP 200 and {result: false, errors: [...]}. A non-2xx therefore means the
// request never reached a handler (proxy down, auth rejection, panic) and is
// reported as a transport failure rather than as an application error. Nothing
// here throws: every path resolves to a UIResponse the caller can branch on.
async function request<T>(
    path: string,
    method: Method,
    data?: unknown,
    signal?: AbortSignal,
    ignoreManager = false,
): Promise<UIResponse<T>> {
    // Callers pass paths as the Go router registers them ('/ui/v1/sources').
    // The prefix is added here, in one place, because a reverse proxy strips it
    // before the server ever sees the request -- so no caller can be expected
    // to know about it.
    const url = withBase(path)
    const options: RequestInit = {
        method,
        headers: {
            Accept: 'application/json',
            'Content-Type': 'application/json',
        },
    }

    if (MUTATING.includes(method)) {
        const token = getCSRFToken()
        if (!token) {
            // Firing anyway guarantees a server-side CSRF rejection whose error
            // message says nothing about the real cause.
            return appFailure<T>(
                `missing csrftoken cookie; cannot send ${method} ${url}. Reload the page to obtain one.`,
            )
        }
        ;(options.headers as Record<string, string>)['X-CSRFToken'] = token
        if (ignoreManager) {
            ;(options.headers as Record<string, string>)[ignoreManagerHeader] = 'true'
        }
    }
    if (signal) {
        options.signal = signal
    }
    if (data !== undefined) {
        options.body = JSON.stringify(data)
    }

    let response: Response
    try {
        response = await fetch(url, options)
    } catch (err) {
        if (signal?.aborted || (err instanceof DOMException && err.name === 'AbortError')) {
            return aborted<T>()
        }
        return failure<T>(err instanceof Error ? err.message : String(err))
    }

    if (!response.ok) {
        return failure<T>(`failed to fetch ${url}. ${response.status}: ${response.statusText}`)
    }

    let body: unknown
    try {
        body = await response.json()
    } catch {
        if (signal?.aborted) {
            return aborted<T>()
        }
        return failure<T>(`invalid JSON response from ${url}. Server may have returned an HTML error page.`)
    }

    // A bare `null` or a JSON array is valid JSON but not an envelope; reading
    // .result off it would throw outside the try above.
    if (typeof body !== 'object' || body === null || Array.isArray(body)) {
        return failure<T>(`unexpected response shape from ${url}`)
    }

    const envelope = body as Partial<UIResponse<T>>
    const validation = envelope.validation
    const errors = envelope.errors ?? []
    const systemLimit = envelope.result ? null : systemLimitOf(envelope.data, errors)
    if (systemLimit) {
        systemLimitGate.report(systemLimit)
    }
    // Another tool manages the object: the person decides, once, whether to
    // change it anyway. A no is the person stopping the change, not a failure:
    // it is reported as aborted, so nothing more is said.
    const manager = envelope.result || ignoreManager || !MUTATING.includes(method) ? null : managerOf(envelope.data)
    if (manager && !signal?.aborted) {
        if (await managedGate.confirm(manager)) {
            return request<T>(path, method, data, signal, true)
        }
        return aborted<T>()
    }
    return {
        result: Boolean(envelope.result),
        data: envelope.data,
        errors,
        ...(systemLimit ? { systemLimit } : {}),
        messages: envelope.messages ?? [],
        validation: {
            // Absent validation means "nothing to report", not "invalid".
            result: validation?.result ?? true,
            fields: validation?.fields ?? {},
            columns: validation?.columns ?? {},
            non_field: validation?.non_field ?? [],
        },
    }
}

export const http = {
    get: <T>(url: string, signal?: AbortSignal) => request<T>(url, 'GET', undefined, signal),
    post: <T>(url: string, data?: unknown, signal?: AbortSignal) => request<T>(url, 'POST', data, signal),
    patch: <T>(url: string, data?: unknown, signal?: AbortSignal) => request<T>(url, 'PATCH', data, signal),
    del: <T>(url: string, signal?: AbortSignal) => request<T>(url, 'DELETE', undefined, signal),
}
