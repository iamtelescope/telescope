import type { RefObject } from 'react'
import { Button, Flex, Label, Popup, Text, User as GravityUser } from '@gravity-ui/uikit'
import { ArrowRightFromSquare, Person } from '@gravity-ui/icons'

import type { User } from '@/api/types'
import { withBase } from './basePath'
import styles from './UserPopover.module.css'

interface UserPopoverProps {
    user: User
    open: boolean
    anchor: RefObject<HTMLElement | null>
    onOpenChange: (open: boolean) => void
}

function fullName(user: User): string | null {
    const name = [user.firstName, user.lastName].filter(Boolean).join(' ')
    return name || null
}

// Opens to the right of the user item in the aside footer. Read-only identity
// details plus logout -- everything configurable lives in the Settings panel.
export function UserPopover({ user, open, anchor, onOpenChange }: UserPopoverProps) {
    return (
        <Popup open={open} anchorElement={anchor.current} placement="right-end" offset={8} onOpenChange={onOpenChange}>
            <div className={styles.popover}>
                <Flex gap="spacing-3" alignItems="center">
                    <GravityUser
                        size="l"
                        className={styles.identity}
                        avatar={
                            user.avatarUrl
                                ? { imgUrl: user.avatarUrl, 'aria-label': user.username }
                                : { icon: Person, title: user.username }
                        }
                        name={user.username}
                        description={fullName(user) ?? undefined}
                    />
                    <Button
                        view="flat"
                        size="m"
                        title="Log out"
                        aria-label="Log out"
                        qa="logout"
                        onClick={() => (window.location.href = withBase('/logout'))}
                    >
                        <Button.Icon>
                            <ArrowRightFromSquare />
                        </Button.Icon>
                    </Button>
                </Flex>

                <Flex gap="spacing-2" alignItems="center" className={styles.meta}>
                    <Text variant="body-1" color="secondary">
                        Signed in via
                    </Text>
                    <Label theme="normal">{user.type}</Label>
                </Flex>

                <Flex direction="column" gap="spacing-2" className={styles.meta}>
                    <Text variant="body-1" color="secondary">
                        Permissions
                    </Text>
                    {user.permissions.length > 0 ? (
                        <Flex gap="spacing-1" wrap>
                            {user.permissions.map((permission) => (
                                <Label key={permission} theme="normal">
                                    {permission}
                                </Label>
                            ))}
                        </Flex>
                    ) : (
                        <Text variant="body-1">No global permissions</Text>
                    )}
                </Flex>
            </div>
        </Popup>
    )
}
