import type { GrantableRole, PermissionChoice, RoleKind } from './roles'

/** A role on an object always gives read: the form shows it ticked and locked. */
export function lockedPermissions(kind: RoleKind): string[] {
    return kind === 'global' ? [] : ['read']
}

/** The permissions a form sends: the locked ones always in, no duplicates, in the catalogue's order. */
export function formPermissions(kind: RoleKind, chosen: string[], catalog: string[]): string[] {
    const wanted = new Set([...lockedPermissions(kind), ...chosen])
    const known = catalog.filter((p) => wanted.has(p))
    const unknown = chosen.filter((p) => !catalog.includes(p))
    return [...known, ...unknown]
}

/** Permissions a role carries that this server's catalogue does not know -- left from another version. */
export function unknownPermissions(permissions: string[], catalog: string[]): string[] {
    return permissions.filter((p) => !catalog.includes(p))
}

/** What a change adds and what it takes away: the two lists the caller must cover. */
export function permissionChange(before: string[], after: string[]): { added: string[]; removed: string[] } {
    return {
        added: after.filter((p) => !before.includes(p)),
        removed: before.filter((p) => !after.includes(p)),
    }
}

/**
 * Why a checkbox is inactive, or '' when it is not. A permission already in
 * the role stays as it is when the caller cannot cover it: they may neither
 * add it nor take it out.
 */
export function choiceReason(choice: PermissionChoice): string {
    return choice.allowed ? '' : `Needs ${choice.needs}`
}

/** Why a role cannot be granted here, or '' when it can. */
export function grantableReason(role: GrantableRole): string {
    if (role.allowed) {
        return ''
    }
    return role.missing.length > 0 ? `You do not hold ${role.missing.join(', ')} here` : 'Not known to this server'
}

export function bindingCountText(n: number): string {
    return n === 1 ? '1 binding' : `${n} bindings`
}

export interface EffectiveRole {
    id: string
    slug: string
    name: string
    /** Null when the role is bound to the user directly. */
    group: { slug: string; name: string } | null
}

/** Every global role a user holds: their own, then their groups', each with where it comes from. */
export function effectiveRoles(
    user: { roles: string[]; groups: { slug: string; name: string; roles: string[] }[] } | null,
    nameOf: (slug: string) => string,
): EffectiveRole[] {
    if (!user) {
        return []
    }
    const direct = user.roles.map((slug) => ({ id: `direct:${slug}`, slug, name: nameOf(slug), group: null }))
    const viaGroups = user.groups.flatMap((g) =>
        g.roles.map((slug) => ({
            id: `${g.slug}:${slug}`,
            slug,
            name: nameOf(slug),
            group: { slug: g.slug, name: g.name },
        })),
    )
    return [...direct, ...viaGroups]
}
