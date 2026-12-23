import { http, type UIResponse } from './http'
import { withListParams, type ListParams, type Page } from './listing'

/** Who owns a view. `source` views belong to the source, `personal` to a user. */
export type SavedViewScope = 'personal' | 'source'

/**
 * How the view reaches the current caller, decided server-side:
 * `user` — their own, `source` — attached to the source, `shared` — someone
 * else's, shared with them. Drives the grouping in the list.
 */
export type SavedViewKind = 'user' | 'source' | 'shared'

export interface SavedViewUser {
    username: string
    first_name: string
    last_name: string
}

export interface SavedViewData {
    columns?: string
    query?: string
    raw_query?: string
    from?: number | string
    to?: number | string
    timeZone?: string
    limit?: number
    graph_group_by?: string
    show_graph?: boolean
    context_columns?: Record<string, string>
}

export interface SavedView {
    slug: string
    name: string
    description: string
    user: SavedViewUser | null
    scope: SavedViewScope
    shared: boolean
    data: SavedViewData
    created_at: string
    updated_at: string
    updated_by: SavedViewUser | null
    version: number
    permissions: string[]
    kind: SavedViewKind
    /** The tool that manages it, such as terraform; absent when none. Plain text from a client. */
    manager?: string
}

export interface SavedViewPayload {
    scope: SavedViewScope
    name: string
    description: string
    shared: boolean
    data: SavedViewData
}

/** Only the owner (or a source editor) may rename, re-save or delete a view. */
export const canEditSavedView = (view: SavedView) => view.permissions.includes('edit')

/**
 * Your own first, then the source's, then other people's shared ones, by name
 * within each. `q` matches the name, description, columns and query.
 */
export function listSavedViews(
    slug: string,
    params: ListParams,
    signal?: AbortSignal,
): Promise<UIResponse<Page<SavedView>>> {
    return http.get<Page<SavedView>>(
        withListParams(`/ui/v1/sources/${encodeURIComponent(slug)}/saved-views`, { ...params }),
        signal,
    )
}

export function getSavedView(slug: string, viewSlug: string, signal?: AbortSignal): Promise<UIResponse<SavedView>> {
    return http.get<SavedView>(
        `/ui/v1/sources/${encodeURIComponent(slug)}/saved-views/${encodeURIComponent(viewSlug)}`,
        signal,
    )
}

export function createSavedView(slug: string, payload: SavedViewPayload): Promise<UIResponse<SavedView>> {
    return http.post<SavedView>(`/ui/v1/sources/${encodeURIComponent(slug)}/saved-views`, payload)
}

export function updateSavedView(
    slug: string,
    viewSlug: string,
    payload: SavedViewPayload,
): Promise<UIResponse<SavedView>> {
    return http.patch<SavedView>(
        `/ui/v1/sources/${encodeURIComponent(slug)}/saved-views/${encodeURIComponent(viewSlug)}`,
        payload,
    )
}

export function deleteSavedView(slug: string, viewSlug: string): Promise<UIResponse<null>> {
    return http.del<null>(`/ui/v1/sources/${encodeURIComponent(slug)}/saved-views/${encodeURIComponent(viewSlug)}`)
}
