import type { SubjectKind } from './connections'
import type { GuardrailOverride, GuardrailResourceKind, SystemOverride } from './guardrails'
import { http, type UIResponse } from './http'

/*
 * Takes the label of the tool that manages an object off it, and changes
 * nothing else. The server asks for no second yes here: these calls are the
 * answer to that question. Each needs the same right as an edit of the object,
 * and for a role binding the right to grant it.
 */

const e = encodeURIComponent
const unmanage = (path: string, body?: unknown): Promise<UIResponse<never>> => http.post<never>(path, body)

export const unmanageConnection = (slug: string) => unmanage(`/ui/v1/connections/${e(slug)}/unmanage`)
export const unmanageSource = (slug: string) => unmanage(`/ui/v1/sources/${e(slug)}/unmanage`)
export const unmanageSavedView = (source: string, view: string) =>
    unmanage(`/ui/v1/sources/${e(source)}/saved-views/${e(view)}/unmanage`)
export const unmanageServiceAccount = (slug: string) => unmanage(`/ui/v1/service-accounts/${e(slug)}/unmanage`)
export const unmanageUser = (username: string) => unmanage(`/ui/v1/rbac/users/${e(username)}/unmanage`)
export const unmanageGroup = (slug: string) => unmanage(`/ui/v1/rbac/groups/${e(slug)}/unmanage`)
export const unmanageRole = (kind: string, slug: string) => unmanage(`/ui/v1/rbac/roles/${e(kind)}/${e(slug)}/unmanage`)
export const unmanageSystemSettings = () => unmanage('/ui/v1/system-settings/unmanage')
export const unmanageGuardrails = (kind: GuardrailResourceKind, slug: string) =>
    unmanage(`/ui/v1/${kind}s/${e(slug)}/guardrails/unmanage`)
export const unmanageOverride = (kind: GuardrailResourceKind, slug: string, subject: GuardrailOverride['subject']) =>
    unmanage(
        `/ui/v1/${kind}s/${e(slug)}/guardrails/overrides/${e(subject.name)}/unmanage?subject_kind=${e(subject.kind)}`,
    )
export const unmanageSystemGuardrails = () => unmanage('/ui/v1/guardrails/system/unmanage')
export const unmanageSystemOverride = (subject: SystemOverride['subject']) =>
    unmanage(`/ui/v1/guardrails/system/overrides/${e(subject.kind)}/${e(subject.name)}/unmanage`)

/** A role held on one object. */
export const unmanageRoleBinding = (
    on: 'connections' | 'sources' | 'service-accounts',
    slug: string,
    subject: { kind: SubjectKind; name: string },
    role: string,
) => unmanage(`/ui/v1/${on}/${e(slug)}/unmanage-role`, { subject, role })

/** A global role, held by the subject directly. */
export const unmanageGlobalRole = (of: 'users' | 'groups' | 'service-accounts', name: string, role: string) =>
    unmanage(`/ui/v1/rbac/${of}/${e(name)}/unmanage-role`, { role })
