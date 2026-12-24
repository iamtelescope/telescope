import { useEffect, useRef, useState } from 'react'

import { previewNamespaces, type NamespacePreview } from '@/api/sources'
import type { SourceDraft } from './sourceDraft'

/**
 * The namespaces that the unsaved settings of a Kubernetes source keep. An edit
 * of the settings leaves the last answer up and says that it is an old one;
 * another connection drops it.
 */
export function useNamespacePreview(draft: SourceDraft) {
    const data = {
        namespace: draft.namespace,
        namespace_label_selector: draft.namespaceLabelSelector,
        namespace_field_selector: draft.namespaceFieldSelector,
    }
    const asked = JSON.stringify(data)
    const [loading, setLoading] = useState(false)
    const [preview, setPreview] = useState<NamespacePreview | null>(null)
    const [previewOf, setPreviewOf] = useState('')
    const [error, setError] = useState('')
    const [fieldErrors, setFieldErrors] = useState<Record<string, string>>({})
    const request = useRef<AbortController | null>(null)

    useEffect(() => {
        request.current?.abort()
        setLoading(false)
        setPreview(null)
        setError('')
    }, [draft.connectionSlug])

    useEffect(() => () => request.current?.abort(), [])

    useEffect(() => {
        setFieldErrors({})
    }, [asked])

    const load = async () => {
        request.current?.abort()
        const ac = new AbortController()
        request.current = ac
        setLoading(true)
        setError('')
        setFieldErrors({})
        const response = await previewNamespaces(draft.connectionSlug, data, ac.signal)
        if (ac.signal.aborted) {
            return
        }
        setLoading(false)
        if (response.result && !response.validation.result) {
            const { namespace, ...rest } = response.validation.fields
            setFieldErrors(namespace ? { namespace } : {})
            setError([...Object.values(rest), ...response.validation.non_field].join('; '))
            return
        }
        if (!response.result || !response.data) {
            setError(response.errors.join('; ') || 'Request failed')
            return
        }
        setError(response.data.error ?? '')
        setPreview(response.data.contexts.length > 0 ? response.data : null)
        setPreviewOf(asked)
    }

    return { loading, preview, current: previewOf === asked, error, fieldErrors, load }
}

export type NamespacePreviewState = ReturnType<typeof useNamespacePreview>
