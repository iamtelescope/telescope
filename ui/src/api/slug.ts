/**
 * The shape every slug has, the same rule the server enforces (AIP-122):
 * 1 to 63 lowercase letters, digits and hyphens, starting with a letter and
 * ending with a letter or digit. A slug is set on create and never changes.
 */
export const SLUG_PATTERN = /^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$/

export const SLUG_MAX_LENGTH = 63

export const SLUG_HINT = 'Lowercase letters, digits and hyphens; starts with a letter, at most 63 characters'

/**
 * Builds a slug from a display name the way the server does when a create
 * leaves the slug empty: lowercase, every run of other characters becomes one
 * hyphen, everything before the first letter is dropped, cut to 63.
 *
 * It can return '' (a name with no latin letters). The form then leaves the
 * slug empty and the server picks one.
 */
export function slugify(name: string): string {
    return name
        .toLowerCase()
        .replace(/[^a-z0-9]+/g, '-')
        .replace(/^[^a-z]+/, '')
        .slice(0, SLUG_MAX_LENGTH)
        .replace(/-+$/, '')
}

export function slugError(slug: string): string {
    return slug && !SLUG_PATTERN.test(slug) ? SLUG_HINT : ''
}
