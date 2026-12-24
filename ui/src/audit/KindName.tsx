import type { ReactNode } from 'react'
import { Flex, Label, Text } from '@gravity-ui/uikit'

const kindLabel = (kind: string) => kind.replace('_', ' ')

/** A kind as a tag before the name: `source` nginx, `service account` shipper. */
export function KindName({ kind, name, extra }: { kind: string | null; name?: ReactNode; extra?: string }) {
    if (!kind) {
        return null
    }
    return (
        <Flex gap="spacing-1" alignItems="center" wrap>
            <Label size="xs">{kindLabel(kind)}</Label>
            {name && <Text>{name}</Text>}
            {extra && <Text color="secondary">{extra}</Text>}
        </Flex>
    )
}
