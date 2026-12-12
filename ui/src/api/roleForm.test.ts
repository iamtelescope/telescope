import { describe, expect, it } from 'vitest'

import {
    bindingCountText,
    effectiveRoles,
    choiceReason,
    formPermissions,
    grantableReason,
    lockedPermissions,
    permissionChange,
    unknownPermissions,
} from './roleForm'

const catalog = ['read', 'use', 'raw_query', 'edit']

describe('role form', () => {
    it('locks read on object roles only', () => {
        expect(lockedPermissions('source')).toEqual(['read'])
        expect(lockedPermissions('global')).toEqual([])
    })

    it('sends read for an object role even when it was not ticked, in catalogue order', () => {
        expect(formPermissions('source', ['raw_query', 'use'], catalog)).toEqual(['read', 'use', 'raw_query'])
        expect(formPermissions('global', ['edit'], catalog)).toEqual(['edit'])
    })

    it('keeps an unknown permission the role already carries', () => {
        expect(formPermissions('source', ['use', 'teleport'], catalog)).toEqual(['read', 'use', 'teleport'])
        expect(unknownPermissions(['read', 'teleport'], catalog)).toEqual(['teleport'])
    })

    it('tells what a change adds and removes', () => {
        expect(permissionChange(['read', 'use'], ['read', 'raw_query'])).toEqual({
            added: ['raw_query'],
            removed: ['use'],
        })
    })

    it('gives a reason only for what is out of reach', () => {
        expect(
            choiceReason({ name: 'use', description: '', operations: [], needs: 'global_use_source', allowed: true }),
        ).toBe('')
        expect(
            choiceReason({ name: 'use', description: '', operations: [], needs: 'global_use_source', allowed: false }),
        ).toBe('Needs global_use_source')
        const role = { slug: 'r', name: 'R', description: '', builtin: false, permissions: [] }
        expect(grantableReason({ ...role, allowed: true, missing: [] })).toBe('')
        expect(grantableReason({ ...role, allowed: false, missing: ['raw_query'] })).toBe(
            'You do not hold raw_query here',
        )
        expect(grantableReason({ ...role, allowed: false, missing: [] })).toBe('Not known to this server')
    })

    it('counts bindings', () => {
        expect(bindingCountText(1)).toBe('1 binding')
        expect(bindingCountText(3)).toBe('3 bindings')
    })
})

describe('effective roles', () => {
    it('lists the direct roles, then the groups ones, with where they come from', () => {
        const user = {
            roles: ['tlsc-auditor'],
            groups: [
                { slug: 'admins', name: 'Admins', roles: ['tlsc-admin'] },
                { slug: 'empty', name: 'Empty', roles: [] },
            ],
        }
        const names: Record<string, string> = { 'tlsc-admin': 'Admin', 'tlsc-auditor': 'Auditor' }
        expect(effectiveRoles(user, (s) => names[s] ?? s)).toEqual([
            { id: 'direct:tlsc-auditor', slug: 'tlsc-auditor', name: 'Auditor', group: null },
            { id: 'admins:tlsc-admin', slug: 'tlsc-admin', name: 'Admin', group: { slug: 'admins', name: 'Admins' } },
        ])
        expect(effectiveRoles(null, (s) => s)).toEqual([])
    })
})
