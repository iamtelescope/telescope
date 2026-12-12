import { Button, DefinitionList, Flex, Label } from '@gravity-ui/uikit'
import { ArrowRightFromSquare } from '@gravity-ui/icons'

import { withBase } from '../basePath'
import { useCurrentUser } from '../BootstrapProvider'

export function ProfileSettings() {
    const user = useCurrentUser()

    return (
        <Flex direction="column" gap="spacing-5">
            <DefinitionList responsive>
                <DefinitionList.Item name="Username">{user.username}</DefinitionList.Item>
                <DefinitionList.Item name="Login type">{user.type}</DefinitionList.Item>
                <DefinitionList.Item name="First name">{user.firstName || '—'}</DefinitionList.Item>
                <DefinitionList.Item name="Last name">{user.lastName || '—'}</DefinitionList.Item>
                <DefinitionList.Item name="Permissions">
                    {user.permissions.length > 0 ? (
                        <Flex gap="spacing-1" wrap>
                            {user.permissions.map((permission) => (
                                <Label key={permission} theme="normal">
                                    {permission}
                                </Label>
                            ))}
                        </Flex>
                    ) : (
                        '—'
                    )}
                </DefinitionList.Item>
                <DefinitionList.Item name="Groups">
                    {user.groups.length > 0 ? (
                        <Flex gap="spacing-1" wrap>
                            {user.groups.map((group) => (
                                <Label key={group.slug} theme="normal">
                                    {group.name}
                                </Label>
                            ))}
                        </Flex>
                    ) : (
                        '—'
                    )}
                </DefinitionList.Item>
            </DefinitionList>

            <Flex>
                <Button view="outlined" onClick={() => (window.location.href = withBase('/logout'))}>
                    <Button.Icon>
                        <ArrowRightFromSquare />
                    </Button.Icon>
                    Logout
                </Button>
            </Flex>
        </Flex>
    )
}
