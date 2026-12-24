import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

// server/internal/domain/rbac/service.go.
//
// NOTE: this User is NOT the whoami User in api/types.ts. The RBAC endpoint
// genuinely returns is_active, last_login and groups; whoami does not. Keep
// them as separate types rather than sharing one that is half-empty depending
// on which endpoint filled it.
export interface RbacGroupRef {
    slug: string
    name: string
    /** Global roles the group grants its members. */
    roles: string[]
}

export interface RbacUser {
    username: string
    first_name: string
    last_name: string
    /** Null for a user who has never logged in. */
    last_login: string | null
    groups: RbacGroupRef[]
    is_active: boolean
    /** "local", "github" or "oidc:<slug>" -- invite-code actions only make sense for "local". */
    provider: string
    /** The login at the provider, as of the last sign-in. Only for GitHub; absent until a sign-in tells it. */
    provider_login?: string
    /** A local user created via invite who has not yet redeemed it. Always false for a non-local user. */
    pending: boolean
    /** When the outstanding invite stops working. Null unless `pending`. */
    invite_expires_at: string | null
    /** Server-decided: the outstanding invite is past its expiry and no longer redeemable. */
    invite_expired: boolean
    /** Global roles bound to the user directly -- not the ones inherited through groups. */
    roles: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
    /** The tool of each granted role that has one, by role slug. */
    role_managers?: Record<string, string>
}

export interface RbacGroupMember {
    username: string
    first_name: string
    last_name: string
    is_active: boolean
    /** Null for a member who has never logged in. */
    last_login: string | null
    /** As in RbacUser. Absent without global_read_user, and for a service account, which does not sign in. */
    provider?: string
    provider_login?: string
}

/** A row of the group list: the count, not the members -- those come with the group itself. */
export interface RbacGroupListEntry {
    slug: string
    name: string
    user_count: number
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/** A group's detail: the count of its members, not the members -- see listGroupMembers. */
export interface RbacGroup {
    /** The group's address: fixed at creation. */
    slug: string
    name: string
    user_count: number
    roles: string[]
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
    /** The tool of each granted role that has one, by role slug. */
    role_managers?: Record<string, string>
    /** An OIDC provider sets who of its users is in the group, at every sign-in. */
    oidc_managed: boolean
}

/** A role as the grant pickers offer it: the slug the API takes, the name people read. */
export interface RoleOption {
    slug: string
    name: string
}

/** The name of a role in `options`, or its slug when the list does not have it. */
export function roleName(options: RoleOption[], slug: string): string {
    return options.find((r) => r.slug === slug)?.name ?? slug
}

// The server allows 150 chars on create but only 64 on update
// (handler.go groupNameMaxCreate/groupNameMaxUpdate). Using the stricter limit
// for BOTH means we never create a group whose name the UI cannot later edit.
// Remove once the server agrees with itself.
export const GROUP_NAME_MAX = 64

// Matches usernameMaxLen in server/internal/auth and cliMaxUsernameLen in
// cmd/telescope/user.go -- every path that can create a user agrees on this.
export const USERNAME_MAX = 64

/**
 * `sort` takes `id`, `username`, `first_name`, `last_name`, `is_active` or
 * `last_login`; `q` matches username, first and last name, and group names.
 * `exclude_group` (a group slug) leaves out that group's members -- the candidates for it.
 */
export function listUsers(
    params: ListParams & { exclude_group?: string },
    signal?: AbortSignal,
): Promise<UIResponse<Page<RbacUser>>> {
    return http.get<Page<RbacUser>>(withListParams('/ui/v1/rbac/users', { ...params }), signal)
}

const userPath = (username: string) => `/ui/v1/rbac/users/${encodeURIComponent(username)}`

/** The UI page of a user. A username may hold any character, so it is encoded. */
export const userHref = (username: string) => `/rbac/users/${encodeURIComponent(username)}`

export function getUser(username: string, signal?: AbortSignal): Promise<UIResponse<RbacUser>> {
    return http.get<RbacUser>(userPath(username), signal)
}

// Blocking takes effect immediately -- the target's existing session (if any)
// stops authenticating on its very next use. See handler.go's comment on
// postSetUserActive.
export function setUserActive(username: string, isActive: boolean): Promise<UIResponse<never>> {
    return http.post<never>(`${userPath(username)}/set-active`, { is_active: isActive })
}

export interface RegeneratedInvite {
    /** Shown exactly once, same treatment as CreatedUser.invite_code. */
    invite_code: string
}

// Clears whatever credential the target currently holds (password or a
// still-pending invite) and issues a fresh one-time code -- re-issuing an
// invite that expired unredeemed, or force-resetting an existing local user's
// password. Only valid for provider === 'local'.
export function regenerateUserInvite(username: string): Promise<UIResponse<RegeneratedInvite>> {
    return http.post<RegeneratedInvite>(`${userPath(username)}/regenerate-invite`)
}

export interface CreateUserInput {
    username: string
    first_name: string
    last_name: string
}

export interface CreatedUser {
    username: string
    first_name?: string
    last_name?: string
    /** Shown exactly once, in this response -- see handler.go's comment on
        createUserResponse.InviteCode. There is no endpoint to fetch it again. */
    invite_code: string
}

// No password is set: the server issues a one-time invite code instead
// (see CreateInvited, server/internal/domain/users/service.go). The new
// user's first login submits it through the ordinary password field, which
// walks them to choosing their own password nobody else -- including
// whoever calls this -- ever sees.
export function createUser(input: CreateUserInput): Promise<UIResponse<CreatedUser>> {
    return http.post<CreatedUser>('/ui/v1/rbac/users', input)
}

/** `sort` takes `id`, `name`, `slug` or `user_count`; `q` matches the name and the slug. */
export function listGroups(params: ListParams, signal?: AbortSignal): Promise<UIResponse<Page<RbacGroupListEntry>>> {
    return http.get<Page<RbacGroupListEntry>>(withListParams('/ui/v1/rbac/groups', { ...params }), signal)
}

/**
 * Name-only subject lists for the access and override pickers. Open with
 * global_read_user (users) or global_read_group (groups), or with grant on any
 * source, connection or service account, or manage_guardrails on any source
 * or connection. They carry no id, so they cannot drive group membership --
 * that is addressed by id and uses /rbac/users instead.
 */
export interface SimpleUser {
    username: string
    first_name: string
    last_name: string
}

export interface SimpleGroup {
    /** What a role grant names the group by. */
    slug: string
    name: string
}

/** People by default; `kind: 'service_account'` lists service accounts instead. */
export function listSimpleUsers(
    params: ListParams & { kind?: 'user' | 'service_account' },
    signal?: AbortSignal,
): Promise<UIResponse<Page<SimpleUser>>> {
    return http.get<Page<SimpleUser>>(withListParams('/ui/v1/rbac/simple-users', { ...params }), signal)
}

export function listSimpleGroups(params: ListParams, signal?: AbortSignal): Promise<UIResponse<Page<SimpleGroup>>> {
    return http.get<Page<SimpleGroup>>(withListParams('/ui/v1/rbac/simple-groups', { ...params }), signal)
}

const groupPath = (slug: string) => `/ui/v1/rbac/groups/${encodeURIComponent(slug)}`

/** One page of a group's members. `sort` takes the user list's keys except `id`. */
export function listGroupMembers(
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<RbacGroupMember>>> {
    return http.get<Page<RbacGroupMember>>(withListParams(`${groupPath(slug)}/members`, { ...params }), signal)
}

export function getGroup(slug: string, signal?: AbortSignal): Promise<UIResponse<RbacGroup>> {
    return http.get<RbacGroup>(groupPath(slug), signal)
}

/** An empty slug asks the server to build one from the name; the response carries the slug it used. */
export function createGroup(input: { slug: string; name: string }): Promise<UIResponse<{ slug: string }>> {
    return http.post<{ slug: string }>('/ui/v1/rbac/groups', input)
}

/** Changes the name only; the slug never changes. */
export function renameGroup(slug: string, name: string): Promise<UIResponse<never>> {
    return http.patch<never>(groupPath(slug), { name })
}

export function deleteGroup(slug: string): Promise<UIResponse<never>> {
    return http.del<never>(groupPath(slug))
}

// Membership is addressed by username; an unknown name fails the whole request.
export function addGroupUsers(slug: string, usernames: string[]): Promise<UIResponse<never>> {
    return http.post<never>(`${groupPath(slug)}/add-users`, { usernames })
}

export function removeGroupUsers(slug: string, usernames: string[]): Promise<UIResponse<never>> {
    return http.post<never>(`${groupPath(slug)}/remove-users`, { usernames })
}

/** Global roles only -- that is all the endpoint supports. */
export function grantGroupRole(slug: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${groupPath(slug)}/grant-role`, { role })
}

export function revokeGroupRole(slug: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${groupPath(slug)}/revoke-role`, { role })
}

/** Global roles only, bound to the user directly. */
export function grantUserRole(username: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${userPath(username)}/grant-role`, { role })
}

export function revokeUserRole(username: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${userPath(username)}/revoke-role`, { role })
}

const serviceAccountPath = (slug: string) => `/ui/v1/rbac/service-accounts/${encodeURIComponent(slug)}`

/** Global roles only, bound to the service account directly. */
export function grantServiceAccountGlobalRole(slug: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${serviceAccountPath(slug)}/grant-role`, { role })
}

export function revokeServiceAccountGlobalRole(slug: string, role: string): Promise<UIResponse<never>> {
    return http.post<never>(`${serviceAccountPath(slug)}/revoke-role`, { role })
}
