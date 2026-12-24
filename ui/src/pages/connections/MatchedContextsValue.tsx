import { Disclosure, Flex, Text } from '@gravity-ui/uikit'

import type { KubeContexts } from './useKubeContexts'

/** What the review step says about the contexts: the count, and the names behind it. */
export function MatchedContextsValue({ source }: { source: KubeContexts }) {
    if (!source.contexts || !source.current) {
        return (
            <Text variant="body-1" color="hint" qa="review-contexts">
                not checked
            </Text>
        )
    }
    const count = `${source.matched.length} of ${source.contexts.length}`
    if (source.matched.length === 0) {
        return <span data-qa="review-contexts">{count}</span>
    }
    return (
        <Disclosure summary={count} qa="review-contexts" keepMounted={false}>
            <Flex direction="column" gap="spacing-1" qa="review-context-names">
                {source.matched.map((c) => (
                    <Text key={c.name} variant="code-1">
                        {c.name}
                    </Text>
                ))}
            </Flex>
        </Disclosure>
    )
}
