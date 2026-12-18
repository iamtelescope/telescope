import {
    kubeconfigFromPath,
    kubernetesAuthMode,
    secretKeys,
    type Connection,
    type ConnectionData,
    type SecretPatch,
} from '@/api/connections'
import { slugError } from '@/api/slug'
import type { FieldErrors } from './kinds/types'
import { secretReentry } from './retarget'

export type StepId = 'target' | 'naming' | 'review'

/** What the validation needs of the server config. */
export interface ServerModes {
    kubeconfigEnabled: boolean
    inCluster: boolean
}

export interface ConnectionDraft {
    /** Present when editing. */
    connection?: Connection
    kind: string
    data: ConnectionData
    secrets: SecretPatch
    name: string
    slug: string
}

const NAMING_FIELDS = ['name', 'slug', 'description']

/** The step with the first refused field. A field of no step belongs to the target. */
export function stepOfErrors(fields: FieldErrors): StepId {
    const names = Object.keys(fields)
    return names.length > 0 && names.every((field) => NAMING_FIELDS.includes(field)) ? 'naming' : 'target'
}

const text = (data: ConnectionData, key: string) => String(data[key] ?? '').trim()

/** Whether the connection has this secret after the save: typed now, or stored and kept. */
function hasSecret({ connection, secrets }: ConnectionDraft, key: string): boolean {
    if (Object.prototype.hasOwnProperty.call(secrets, key)) {
        return Boolean(secrets[key])
    }
    const stored = connection?.secrets?.[key]
    return stored?.set === true || stored?.unreadable === true
}

function validateSql(data: ConnectionData): FieldErrors {
    const errors: FieldErrors = {}
    if (!text(data, 'host')) {
        errors.host = 'Host is required'
    }
    const port = Number(data.port)
    if (!text(data, 'port')) {
        errors.port = 'Port is required'
    } else if (!Number.isInteger(port) || port < 1 || port > 65535) {
        errors.port = 'Port must be a whole number from 1 to 65535'
    }
    if (!text(data, 'user')) {
        errors.user = 'User is required'
    }
    return errors
}

function serverProblem(server: string): string {
    if (!server) {
        return 'Server is required'
    }
    let url: URL
    try {
        url = new URL(server)
    } catch {
        return 'Server must be a URL: https://host[:port]'
    }
    if (url.protocol !== 'https:') {
        return 'Server must be an https URL'
    }
    if (!url.hostname) {
        return 'Server must name a host'
    }
    if (url.username || url.password) {
        return 'Server must not carry a user name or password'
    }
    if (url.search || url.hash) {
        return 'Server must not have a query or a fragment'
    }
    return ''
}

const CERTIFICATE = /-----BEGIN CERTIFICATE-----[\s\S]+?-----END CERTIFICATE-----/

function validateCluster(draft: ConnectionDraft): FieldErrors {
    const errors: FieldErrors = {}
    const server = serverProblem(String(draft.data.server ?? ''))
    if (server) {
        errors.server = server
    }
    if (text(draft.data, 'ca_data') && !CERTIFICATE.test(text(draft.data, 'ca_data'))) {
        errors.ca_data = 'Expected a PEM certificate'
    }
    const cert = text(draft.data, 'client_cert_data')
    const key = hasSecret(draft, 'client_key_data')
    const token = hasSecret(draft, 'token')
    if (cert && !CERTIFICATE.test(cert)) {
        errors.client_cert_data = 'Expected a PEM certificate'
    }
    if (token && (cert || key)) {
        errors.token = 'Use a token or a client certificate, not both'
    } else if (cert && !key) {
        errors.client_key_data = 'The client certificate needs its key'
    } else if (key && !cert) {
        errors.client_cert_data = 'The client key needs its certificate'
    } else if (!token && !cert) {
        const message = 'A token, or a client certificate with its key, is required'
        errors.token = message
        errors.client_cert_data = message
    }
    return errors
}

/** Why the pasted text cannot be a kubeconfig, or '' when nothing is pasted. */
export function kubeconfigProblem(secrets: SecretPatch): string {
    const entered = (secrets.kubeconfig ?? '').trim()
    return !entered || entered.includes('apiVersion') ? '' : 'Kubeconfig content must be YAML containing apiVersion'
}

function validateKubernetes(draft: ConnectionDraft, modes: ServerModes): FieldErrors {
    const errors: FieldErrors = {}
    const parallel = draft.data.max_concurrent_requests
    if (parallel !== undefined && (parallel === '' || !Number.isInteger(Number(parallel)) || Number(parallel) < 1)) {
        errors.max_concurrent_requests = 'Expected a whole number, 1 or more'
    }
    switch (kubernetesAuthMode(draft.data)) {
        case 'credentials':
            return { ...errors, ...validateCluster(draft) }
        case 'in_cluster':
            if (!modes.inCluster) {
                errors.auth_mode = 'The server does not run in a pod with a ServiceAccount token'
            }
            return errors
        case 'kubeconfig':
            if (!modes.kubeconfigEnabled) {
                errors.auth_mode = 'The kubeconfig mode is switched off in the server config'
            } else if (!kubeconfigFromPath(draft.data)) {
                const problem = kubeconfigProblem(draft.secrets)
                if (problem) {
                    errors.kubeconfig = problem
                } else if (!hasSecret(draft, 'kubeconfig')) {
                    errors.kubeconfig = 'The kubeconfig content or a path to it is required'
                }
            }
            return errors
    }
}

export function validateTarget(draft: ConnectionDraft, modes: ServerModes): FieldErrors {
    const errors: FieldErrors = {}
    switch (draft.kind) {
        case 'clickhouse':
        case 'starrocks':
            Object.assign(errors, validateSql(draft.data))
            break
        case 'docker':
            if (!text(draft.data, 'address')) {
                errors.address = 'Address is required'
            }
            break
        case 'kubernetes':
            Object.assign(errors, validateKubernetes(draft, modes))
            break
        default:
            return { kind: 'Type is required' }
    }
    for (const key of secretKeys(draft.kind, draft.data)) {
        if (secretReentry(draft.connection, draft.data, draft.secrets, key) === 'reenter') {
            errors[key] = 'The address changed: enter it again or clear it'
        }
    }
    return errors
}

export function validateNaming(draft: ConnectionDraft): FieldErrors {
    const errors: FieldErrors = {}
    if (!draft.name.trim()) {
        errors.name = 'Name is required'
    }
    const slug = slugError(draft.slug)
    if (slug) {
        errors.slug = slug
    }
    return errors
}

/** What stops the reader from leaving a step; empty when nothing does. */
export function validateStep(step: StepId, draft: ConnectionDraft, modes: ServerModes): FieldErrors {
    switch (step) {
        case 'target':
            return validateTarget(draft, modes)
        case 'naming':
            return validateNaming(draft)
        case 'review':
            return {}
    }
}

/** `errors` without the ones about a value that `after` changed. */
export function withoutChanged(
    errors: FieldErrors,
    before: Record<string, unknown>,
    after: Record<string, unknown>,
): FieldErrors {
    return Object.fromEntries(Object.entries(errors).filter(([key]) => before[key] === after[key]))
}
