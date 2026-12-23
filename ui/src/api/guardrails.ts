import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

export type GuardrailResourceKind = 'connection' | 'source'

export interface GuardrailResource {
    kind: GuardrailResourceKind
    /** Empty when the caller cannot see the connection a value comes from. */
    name: string
}

export type GuardrailCounter =
    | 'concurrent'
    | 'concurrent_per_user'
    | 'rate'
    | 'rate_per_user'
    | 'streams'
    | 'streams_per_user'

export interface RateLimit {
    requests: number
    period_ms: number
}

/** server/internal/web/handlers/guardrails limitsJSON. `null` is "no limit". */
export interface Limits {
    max_concurrent: number | null
    max_concurrent_per_user: number | null
    rate: RateLimit | null
    rate_per_user: RateLimit | null
    /** Always set: 1 s to 300 s. */
    timeout_ms: number
    max_time_range_ms: number | null
    /** MCP log queries: `null` is the server's maximum. A value can only lower it. */
    mcp_logs_max_rows: number | null
    mcp_logs_max_bytes: number | null
    /** Live log streams (tails): counted apart from the queries. */
    max_streams: number | null
    max_streams_per_user: number | null
    max_stream_bytes_per_minute: number | null
    max_stream_targets: number | null
    update_time?: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export interface EffectiveValue<T> {
    value: T
    from: GuardrailResource
}

/** What applies once the connection's limits are taken into account. */
export interface EffectiveGuardrails {
    max_concurrent: EffectiveValue<number> | null
    max_concurrent_per_user: EffectiveValue<number> | null
    rate: EffectiveValue<RateLimit> | null
    rate_per_user: EffectiveValue<RateLimit> | null
    timeout: { value_ms: number; from: GuardrailResource }
    max_time_range: { value_ms: number; from: GuardrailResource } | null
    /** `from` is null when the value is the server's maximum. */
    mcp_logs_max_rows: { value: number; from: GuardrailResource | null }
    mcp_logs_max_bytes: { value: number; from: GuardrailResource | null }
    max_streams: EffectiveValue<number> | null
    max_streams_per_user: EffectiveValue<number> | null
    max_stream_bytes_per_minute: EffectiveValue<number> | null
    max_stream_targets: EffectiveValue<number> | null
}

export interface SourceGuardrails {
    guardrails: Limits
    effective: EffectiveGuardrails
}

export interface QuotaCounter {
    resource: GuardrailResource
    counter: GuardrailCounter
    used: number
    limit: number
    period_ms: number | null
    reset_in_ms: number | null
}

export interface Quota {
    timeout_ms: number
    timeout_from: GuardrailResource
    max_time_range_ms: number | null
    max_time_range_from: GuardrailResource | null
    mcp_logs_max_rows: number
    mcp_logs_max_bytes: number
    /** `null` when no limit is set on the connection or the source. */
    max_stream_bytes_per_minute: EffectiveValue<number> | null
    max_stream_targets: EffectiveValue<number> | null
    counters: QuotaCounter[]
    /** Where the caller has an override: its per-user limits there are its own. */
    personal: GuardrailResource[]
}

export interface GuardrailUsage {
    resource: GuardrailResource
    counter: GuardrailCounter
    /** Not set for a limit on everyone. */
    subject: { kind: string; name: string } | null
    token_slugs: string[]
    used: number
    limit: number
    period_ms: number | null
    oldest_start_time: string | null
    reset_time: string | null
    /** The limit comes from the subject's override. */
    has_override: boolean
}

export interface GuardrailUsageFilter {
    kind?: GuardrailResourceKind
    name?: string
}

/** The `data.limit` a read refused by a limit carries next to its message. */
export interface LimitRefusal {
    kind: GuardrailResourceKind
    name: string
    counter: GuardrailCounter
    limit: number
    period_ms: number
    retry_after_ms: number
}

function guardrailsPath(kind: GuardrailResourceKind, slug: string): string {
    return `/ui/v1/${kind === 'connection' ? 'connections' : 'sources'}/${encodeURIComponent(slug)}/guardrails`
}

export function getConnectionGuardrails(slug: string, signal?: AbortSignal): Promise<UIResponse<Limits>> {
    return http.get<Limits>(guardrailsPath('connection', slug), signal)
}

export function getSourceGuardrails(slug: string, signal?: AbortSignal): Promise<UIResponse<SourceGuardrails>> {
    return http.get<SourceGuardrails>(guardrailsPath('source', slug), signal)
}

/** Replaces the whole set: a limit left `null` is removed. */
export function updateGuardrails(
    kind: GuardrailResourceKind,
    slug: string,
    limits: Limits,
): Promise<UIResponse<Limits>> {
    return http.patch<Limits>(guardrailsPath(kind, slug), limits)
}

export function getQuota(slug: string, signal?: AbortSignal): Promise<UIResponse<Quota>> {
    return http.get<Quota>(`/ui/v1/sources/${encodeURIComponent(slug)}/quota`, signal)
}

export function listGuardrailUsage(
    params: ListParams & GuardrailUsageFilter,
    signal?: AbortSignal,
): Promise<UIResponse<Page<GuardrailUsage>>> {
    return http.get<Page<GuardrailUsage>>(withListParams('/ui/v1/guardrails/usage', { ...params }), signal)
}

/** The limit that refused a read, or null when it failed for any other reason. */
export function limitRefusal(response: UIResponse<unknown>): LimitRefusal | null {
    if (response.result) {
        return null
    }
    const data = response.data as { limit?: LimitRefusal } | null | undefined
    return data?.limit ?? null
}

/** One connection or source and its limits -- a row of the limits overview. */
export interface ConfiguredGuardrails {
    resource: GuardrailResource
    name: string
    guardrails: Limits
}

export function listGuardrails(
    params: ListParams & { kind?: GuardrailResourceKind },
    signal?: AbortSignal,
): Promise<UIResponse<Page<ConfiguredGuardrails>>> {
    return http.get<Page<ConfiguredGuardrails>>(withListParams('/ui/v1/guardrails', { ...params }), signal)
}

export type GuardrailSubjectKind = 'user' | 'service_account'

/**
 * One person's or service account's own per-user limits on a connection or a
 * source. Each value: `null` is as on the resource, `0` (requests `0` for a
 * rate) is no limit. The timeout has no "no limit".
 */
export interface GuardrailOverride {
    resource: GuardrailResource
    name: string
    subject: { kind: GuardrailSubjectKind; name: string }
    max_concurrent_per_user: number | null
    rate_per_user: RateLimit | null
    timeout_ms: number | null
    max_time_range_ms: number | null
    /** `null` is as on the resource; there is no "no limit" for these two. */
    mcp_logs_max_rows: number | null
    mcp_logs_max_bytes: number | null
    max_streams_per_user: number | null
    max_stream_bytes_per_minute: number | null
    max_stream_targets: number | null
    bypass_shared: boolean
    create_time: string
    update_time: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export interface GuardrailOverrideBody {
    subject?: string
    subject_kind?: GuardrailSubjectKind
    max_concurrent_per_user: number | null
    rate_per_user: RateLimit | null
    timeout_ms: number | null
    max_time_range_ms: number | null
    /** `null` is as on the resource; there is no "no limit" for these two. */
    mcp_logs_max_rows: number | null
    mcp_logs_max_bytes: number | null
    max_streams_per_user: number | null
    max_stream_bytes_per_minute: number | null
    max_stream_targets: number | null
    bypass_shared: boolean
}

function overridesPath(kind: GuardrailResourceKind, slug: string): string {
    return `${guardrailsPath(kind, slug)}/overrides`
}

function overridePath(kind: GuardrailResourceKind, slug: string, subject: GuardrailOverride['subject']): string {
    const query = new URLSearchParams({ subject_kind: subject.kind })
    return `${overridesPath(kind, slug)}/${encodeURIComponent(subject.name)}?${query}`
}

export function listOverrides(
    kind: GuardrailResourceKind,
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<GuardrailOverride>>> {
    return http.get<Page<GuardrailOverride>>(withListParams(overridesPath(kind, slug), { ...params }), signal)
}

/** A subject's overrides, only on what the caller may edit unless it has view_guardrail_usage. */
export function listSubjectOverrides(
    kind: GuardrailSubjectKind,
    name: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<GuardrailOverride>>> {
    const base =
        kind === 'service_account'
            ? `/ui/v1/service-accounts/${encodeURIComponent(name)}/guardrail-overrides`
            : `/ui/v1/rbac/users/${encodeURIComponent(name)}/guardrail-overrides`
    return http.get<Page<GuardrailOverride>>(withListParams(base, { ...params }), signal)
}

export function createOverride(
    kind: GuardrailResourceKind,
    slug: string,
    body: GuardrailOverrideBody,
): Promise<UIResponse<GuardrailOverride>> {
    return http.post<GuardrailOverride>(overridesPath(kind, slug), body)
}

/** Replaces every value of the override. */
export function updateOverride(
    kind: GuardrailResourceKind,
    slug: string,
    subject: GuardrailOverride['subject'],
    body: GuardrailOverrideBody,
): Promise<UIResponse<GuardrailOverride>> {
    return http.patch<GuardrailOverride>(overridePath(kind, slug, subject), body)
}

export function deleteOverride(
    kind: GuardrailResourceKind,
    slug: string,
    subject: GuardrailOverride['subject'],
): Promise<UIResponse<unknown>> {
    return http.del<unknown>(overridePath(kind, slug, subject))
}

/** Limits on calls to Telescope itself, per person or service account. `null` is "no limit". */
export interface SystemLimits {
    api_rate_per_user: RateLimit | null
    mcp_rate_per_user: RateLimit | null
    update_time?: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

/**
 * One person's or service account's own system limits. Each value: `null` is
 * as for everyone, requests `0` is no limit.
 */
export interface SystemOverride {
    subject: { kind: GuardrailSubjectKind; name: string }
    api_rate_per_user: RateLimit | null
    mcp_rate_per_user: RateLimit | null
    create_time: string
    update_time: string
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export interface SystemOverrideBody {
    subject?: string
    subject_kind?: GuardrailSubjectKind
    api_rate_per_user: RateLimit | null
    mcp_rate_per_user: RateLimit | null
}

const SYSTEM_PATH = '/ui/v1/guardrails/system'

function systemOverridePath(subject: SystemOverride['subject']): string {
    return `${SYSTEM_PATH}/overrides/${encodeURIComponent(subject.kind)}/${encodeURIComponent(subject.name)}`
}

export function getSystemGuardrails(signal?: AbortSignal): Promise<UIResponse<SystemLimits>> {
    return http.get<SystemLimits>(SYSTEM_PATH, signal)
}

/** Replaces both limits: one left `null` is removed. */
export function updateSystemGuardrails(limits: SystemLimits): Promise<UIResponse<SystemLimits>> {
    return http.patch<SystemLimits>(SYSTEM_PATH, limits)
}

export function listSystemOverrides(
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<SystemOverride>>> {
    return http.get<Page<SystemOverride>>(withListParams(`${SYSTEM_PATH}/overrides`, { ...params }), signal)
}

/** Fails with "not found" when the subject has no system override. */
export function getSystemOverride(
    subject: SystemOverride['subject'],
    signal?: AbortSignal,
): Promise<UIResponse<SystemOverride>> {
    return http.get<SystemOverride>(systemOverridePath(subject), signal)
}

export function createSystemOverride(body: SystemOverrideBody): Promise<UIResponse<SystemOverride>> {
    return http.post<SystemOverride>(`${SYSTEM_PATH}/overrides`, body)
}

/** Replaces both values of the override. */
export function updateSystemOverride(
    subject: SystemOverride['subject'],
    body: SystemOverrideBody,
): Promise<UIResponse<SystemOverride>> {
    return http.patch<SystemOverride>(systemOverridePath(subject), body)
}

export function deleteSystemOverride(subject: SystemOverride['subject']): Promise<UIResponse<unknown>> {
    return http.del<unknown>(systemOverridePath(subject))
}
