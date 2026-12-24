import { useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router-dom'
import { Button, Menu } from '@gravity-ui/uikit'
import { Database, Ellipsis, HeartPulse, Pencil, ShieldKeyhole } from '@gravity-ui/icons'

import { canEditSource, canGrantSource, type Source } from '@/api/sources'
import styles from './SourceMenu.module.css'

/** The name of the source in the trail with its menu, which shows while the pointer is on either. */
export function SourceCrumb({ children, source }: { children: ReactNode; source: Source | null }) {
    return (
        <span className={styles.crumb} data-qa="source-crumb">
            {children}
            {source && <SourceMenu source={source} />}
        </span>
    )
}

/** The pages of the source being explored. */
function SourceMenu({ source }: { source: Source }) {
    const navigate = useNavigate()
    const [open, setOpen] = useState(false)
    const base = `/sources/${source.slug}`

    const go = (path: string) => {
        setOpen(false)
        navigate(path)
    }

    return (
        <Menu
            open={open}
            onOpenChange={setOpen}
            placement="bottom-start"
            trigger={
                <Button
                    view="flat"
                    size="s"
                    aria-label="Source actions"
                    className={open ? `${styles.button} ${styles.open}` : styles.button}
                    qa="source-menu"
                >
                    <Button.Icon>
                        <Ellipsis />
                    </Button.Icon>
                </Button>
            }
        >
            <Menu.Item icon={<Database />} onClick={() => go(base)} qa="source-menu-view">
                View
            </Menu.Item>
            {canEditSource(source) && (
                <Menu.Item icon={<Pencil />} onClick={() => go(`${base}/edit`)} qa="source-menu-edit">
                    Edit
                </Menu.Item>
            )}
            {canGrantSource(source) && (
                <Menu.Item icon={<ShieldKeyhole />} onClick={() => go(`${base}?tab=access`)} qa="source-menu-access">
                    Access control
                </Menu.Item>
            )}
            {/* The condition of the tab itself, on the source's page. */}
            {(source.kind === 'kubernetes' || canEditSource(source)) && (
                <Menu.Item icon={<HeartPulse />} onClick={() => go(`${base}?tab=status`)} qa="source-menu-status">
                    Status
                </Menu.Item>
            )}
        </Menu>
    )
}
