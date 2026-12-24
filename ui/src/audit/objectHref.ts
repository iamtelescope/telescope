import type { AuditEvent } from '@/api/audit'
import { userHref } from '@/api/rbac'
import { roleHref } from '@/api/roles'

export type AuditParty = 'actor' | 'target' | 'subject'

const slugHref = (base: string) => (slug: string) => `${base}/${encodeURIComponent(slug)}`

const PAGES: Record<string, (name: string, event: AuditEvent) => string | null> = {
    connection: slugHref('/connections'),
    source: slugHref('/sources'),
    service_account: slugHref('/service-accounts'),
    group: slugHref('/rbac/groups'),
    user: userHref,
    // A slug names a role only within its kind, which the record keeps aside.
    role: (name, event) => (typeof event.details?.kind === 'string' ? roleHref(event.details.kind, name) : null),
}

export function partyOf(event: AuditEvent, party: AuditParty) {
    switch (party) {
        case 'actor':
            return { kind: event.actor_kind, id: event.actor_id, name: event.actor_name, link: event.actor_link }
        case 'target':
            return { kind: event.target_kind, id: event.target_id, name: event.target_slug, link: event.target_link }
        case 'subject':
            return {
                kind: event.subject_kind,
                id: event.subject_id,
                name: event.subject_name,
                link: event.subject_link,
            }
    }
}

/**
 * The page of who or what a record names, or null when there is none to open:
 * the server says whether the object is still there and open to this reader.
 */
export function objectHref(event: AuditEvent, party: AuditParty): string | null {
    const { kind, name, link } = partyOf(event, party)
    return link && kind && name ? (PAGES[kind]?.(name, event) ?? null) : null
}
