import { useMemo } from 'react'
import { highlight } from 'flyql/highlight'
// The rules that bind each token class to a colour live in the editor's
// stylesheet, so it is imported rather than relied on: a page can show a
// highlighted expression without ever mounting an editor. The colours those
// rules resolve to are the app's own -- see the FlyQL palette in index.css.
import 'flyql-react/flyql.css'

import styles from './FlyqlHighlight.module.css'

interface FlyqlHighlightProps {
    value: string
    /** 'columns' for a column list, 'query' for a filter expression. */
    mode?: 'query' | 'columns'
    className?: string
}

/**
 * A FlyQL expression rendered read-only, coloured the way the editor colours it.
 *
 * For places that display an expression rather than accept one -- a summary, a
 * detail row -- where a disabled editor would be far too much chrome and plain
 * text loses the structure that makes a pipeline readable at a glance.
 *
 * `flyql/highlight` is standalone: it tokenises without a schema or a registry,
 * so this stays a pure function of the string. It escapes the text itself,
 * which is what makes the innerHTML safe -- every span it emits is its own.
 */
export function FlyqlHighlight({ value, mode = 'columns', className }: FlyqlHighlightProps) {
    const html = useMemo(() => highlight(value, { mode }), [value, mode])

    return (
        <span
            className={className ? `${styles.code} ${className}` : styles.code}
            dangerouslySetInnerHTML={{ __html: html }}
        />
    )
}
