import type { MouseEvent, ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Flex, Icon, Link, type IconData } from '@gravity-ui/uikit'
import { Database, PlugConnection } from '@gravity-ui/icons'

export type ObjectLinkKind = 'connection' | 'source'

/** The icons of the menu sections the objects are listed in. */
const ICONS: Record<ObjectLinkKind, IconData> = {
    connection: PlugConnection,
    source: Database,
}

interface ObjectLinkProps {
    kind: ObjectLinkKind
    href: string
    qa?: string
    children: ReactNode
}

/** A connection or a source in a table cell: the icon of its kind and its name, a link to its page. */
export function ObjectLink({ kind, href, qa, children }: ObjectLinkProps) {
    const navigate = useNavigate()
    return (
        <Flex gap="spacing-2" alignItems="center">
            <Icon data={ICONS[kind]} size={14} />
            <Link
                href={href}
                onClick={(event: MouseEvent<HTMLAnchorElement>) => {
                    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) {
                        return
                    }
                    event.preventDefault()
                    navigate(href)
                }}
                qa={qa}
            >
                {children}
            </Link>
        </Flex>
    )
}
