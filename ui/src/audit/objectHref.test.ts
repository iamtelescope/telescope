import { describe, expect, it } from 'vitest'

import type { AuditEvent } from '@/api/audit'
import { objectHref } from './objectHref'

const event = (over: Partial<AuditEvent>) =>
    ({
        actor_kind: 'user',
        actor_name: 'a/b',
        actor_link: true,
        target_kind: 'source',
        target_slug: 'nginx',
        target_link: true,
        subject_kind: null,
        subject_name: null,
        subject_link: false,
        details: null,
        ...over,
    }) as AuditEvent

describe('objectHref', () => {
    it('leads to the page of each kind', () => {
        expect(objectHref(event({}), 'actor')).toBe('/rbac/users/a%2Fb')
        expect(objectHref(event({}), 'target')).toBe('/sources/nginx')
        expect(objectHref(event({ target_kind: 'connection' }), 'target')).toBe('/connections/nginx')
        expect(objectHref(event({ actor_kind: 'service_account', actor_name: 'ci' }), 'actor')).toBe(
            '/service-accounts/ci',
        )
        expect(objectHref(event({ subject_kind: 'group', subject_name: 'ops', subject_link: true }), 'subject')).toBe(
            '/rbac/groups/ops',
        )
    })

    it('needs the kind of a role', () => {
        const role = { target_kind: 'role' as AuditEvent['target_kind'], target_slug: 'reader' }
        expect(objectHref(event({ ...role, details: { kind: 'source' } }), 'target')).toBe('/rbac/roles/source/reader')
        expect(objectHref(event(role), 'target')).toBeNull()
    })

    it('is null when the server gives no link, and for what has no page', () => {
        expect(objectHref(event({ target_link: false }), 'target')).toBeNull()
        expect(objectHref(event({ target_kind: 'global' }), 'target')).toBeNull()
        expect(objectHref(event({}), 'subject')).toBeNull()
    })
})
