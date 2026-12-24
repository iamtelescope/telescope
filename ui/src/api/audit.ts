import { http, type UIResponse } from './http'
import type { User } from './types'

/** One record of the audit log (server/internal/web/handlers/audit). */
export interface AuditEvent {
    id: number
    time: string
    action: string
    category: 'change' | 'activity' | 'maintenance'
    outcome: 'ok' | 'denied'
    reason: string | null
    actor_kind: 'user' | 'service_account' | 'system' | 'anonymous'
    actor_id: number | null
    actor_name: string
    token_slug: string | null
    token_prefix: string | null
    via: string
    /** Null unless the reader holds view_audit_log, or it is the reader's own history. */
    ip: string | null
    user_agent: string | null
    request_id: string | null
    target_kind: AuditObjectKind | 'global'
    target_id: number | null
    target_slug: string
    subject_kind: string | null
    subject_id: number | null
    subject_name: string | null
    changes: Record<string, unknown> | null
    details: Record<string, unknown> | null
    /** The object still exists under this name and the reader may open its page. */
    actor_link: boolean
    target_link: boolean
    subject_link: boolean
}

export type AuditObjectKind = 'connection' | 'source' | 'service_account' | 'group' | 'user'

export interface AuditPage {
    items: AuditEvent[]
    /** Records matching the filter in the window, across all pages. */
    total: number
}

export interface AuditQuery {
    filter?: string
    start: Date
    end: Date
    offset?: number
    pageSize?: number
    /** A field of the filter; without one the newest record is first. */
    sort?: string
    order?: 'asc' | 'desc'
}

/** The fields a filter may name (domain/audit/filter.go); `changes` and `details` take a path. */
export const AUDIT_FILTER_FIELDS = [
    'id',
    'create_time',
    'action',
    'category',
    'outcome',
    'reason',
    'actor_kind',
    'actor_id',
    'actor_name',
    'token_slug',
    'token_prefix',
    'via',
    'ip',
    'user_agent',
    'request_id',
    'target_kind',
    'target_id',
    'target_slug',
    'subject_kind',
    'subject_id',
    'subject_name',
    'changes',
    'details',
]

function auditPath(path: string, q: AuditQuery): string {
    const params = new URLSearchParams()
    params.set('start_time', q.start.toISOString())
    params.set('end_time', q.end.toISOString())
    if (q.filter) {
        params.set('filter', q.filter)
    }
    if (q.offset) {
        params.set('offset', String(q.offset))
    }
    if (q.pageSize) {
        params.set('page_size', String(q.pageSize))
    }
    if (q.sort) {
        params.set('sort', q.sort)
        params.set('order', q.order ?? 'asc')
    }
    return `${path}?${params.toString()}`
}

/** One field a filter may name, its FlyQL type and the values the server knows of. */
export interface AuditFilterField {
    name: string
    type: 'string' | 'int' | 'json'
    values: string[]
}

export function getAuditFilterSchema(signal?: AbortSignal): Promise<UIResponse<{ fields: AuditFilterField[] }>> {
    return http.get<{ fields: AuditFilterField[] }>('/ui/v1/audit/schema', signal)
}

/** The editor's schema: types for operators, known values for autocomplete, JSON fields open to paths. */
export function filterColumns(fields: AuditFilterField[] | null): Record<string, unknown> {
    const plain: Record<string, unknown> = {}
    const list = fields ?? AUDIT_FILTER_FIELDS.map((name) => ({ name, type: 'string' as const, values: [] }))
    for (const f of list) {
        plain[f.name] = { type: f.type, suggest: true, autocomplete: true, values: f.values }
    }
    return plain
}

export type AuditLoader = (q: AuditQuery, signal?: AbortSignal) => Promise<UIResponse<AuditPage>>

/** The whole log; needs view_audit_log. */
export const listAuditEvents: AuditLoader = (q, signal) => http.get<AuditPage>(auditPath('/ui/v1/audit', q), signal)

/** The signed-in person's own history. */
export const listMyAuditEvents: AuditLoader = (q, signal) =>
    http.get<AuditPage>(auditPath('/ui/v1/audit/mine', q), signal)

/**
 * The history of one object; needs view_audit_log, or view_history on it, global_read_user for a person,
 * global_read_group for a group.
 */
export function historyLoader(kind: AuditObjectKind, name: string): AuditLoader {
    return (q, signal) =>
        http.get<AuditPage>(
            auditPath(`/ui/v1/audit/history/${encodeURIComponent(kind)}/${encodeURIComponent(name)}`, q),
            signal,
        )
}

/** The global view_audit_log permission: the whole audit log. */
export function canViewAuditLog(user: User): boolean {
    return user.permissions.includes('view_audit_log')
}

/** view_history on a connection, source or service account, or the whole log. */
export function canViewHistory(user: User, object: { permissions: string[] }): boolean {
    return canViewAuditLog(user) || object.permissions.includes('view_history')
}
