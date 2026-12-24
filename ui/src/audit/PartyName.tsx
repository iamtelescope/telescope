import type { MouseEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { Link } from '@gravity-ui/uikit'

import type { AuditEvent } from '@/api/audit'
import { objectHref, partyOf, type AuditParty } from './objectHref'

interface PartyNameProps {
    event: AuditEvent
    party: AuditParty
    /** Called when a click leaves for the page, so a panel over it can close. */
    onNavigate?: () => void
}

/** The name of who or what a record is about, a link where there is a page to open. */
export function PartyName({ event, party, onNavigate }: PartyNameProps) {
    const navigate = useNavigate()
    const { name } = partyOf(event, party)
    const href = objectHref(event, party)
    if (!href) {
        return <>{name}</>
    }
    return (
        <Link
            href={href}
            qa={`audit-${party}-link`}
            onClick={(click: MouseEvent<HTMLAnchorElement>) => {
                // The row under the link opens the record; the link does not.
                click.stopPropagation()
                if (click.metaKey || click.ctrlKey || click.shiftKey || click.button !== 0) {
                    return
                }
                click.preventDefault()
                onNavigate?.()
                navigate(href)
            }}
        >
            {name}
        </Link>
    )
}
