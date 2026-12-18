import { useMemo } from 'react'
import hljs from 'highlight.js/lib/core'
import sql from 'highlight.js/lib/languages/sql'

import styles from './SqlHighlight.module.css'

hljs.registerLanguage('sql', sql)

/**
 * SQL rendered read-only. Custom, because Gravity has no code block, and Monaco
 * is far too heavy to show a text. highlight.js escapes the text itself, which
 * is what makes the innerHTML safe.
 */
export function SqlHighlight({ value, className, qa }: { value: string; className?: string; qa?: string }) {
    const html = useMemo(() => hljs.highlight(value, { language: 'sql' }).value, [value])
    return (
        <pre
            className={className ? `${styles.code} ${className}` : styles.code}
            data-qa={qa}
            dangerouslySetInnerHTML={{ __html: html }}
        />
    )
}
