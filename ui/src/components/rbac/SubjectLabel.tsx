import { Flex, Text } from '@gravity-ui/uikit'

/**
 * A subject as people read it. `name` is the address (a username or a group
 * slug); `title` is a group's display name, which is not unique -- so the slug
 * always sits beside it, and two groups called the same stay apart. A name
 * that is the slug itself (a default group as created) is said once.
 */
export function SubjectLabel({ name, title }: { name: string; title?: string }) {
    if (!title || title === name) {
        return <>{name}</>
    }
    return (
        <Flex gap="spacing-2" alignItems="baseline" as="span">
            <span>{title}</span>
            <Text color="secondary" variant="caption-2">
                {name}
            </Text>
        </Flex>
    )
}
