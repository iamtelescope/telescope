import { useNavigate } from 'react-router-dom'
import { Card, Flex, Icon, Text } from '@gravity-ui/uikit'
import type { IconData } from '@gravity-ui/uikit'
import { Key, Persons, PersonsLock, ShieldKeyhole } from '@gravity-ui/icons'

import { useCurrentUser } from '@/app/BootstrapProvider'
import { Page } from '@/components/layout/Page'
import styles from './RbacHome.module.css'

interface Entry {
    to: string
    icon: IconData
    title: string
    description: string
    permission: string
}

const ENTRIES: Entry[] = [
    {
        to: '/rbac/roles',
        icon: Key,
        title: 'Roles',
        description:
            'Roles determine the access levels and permissions assigned to users, enabling control over actions within your organization.',
        permission: 'global_read_role',
    },
    {
        to: '/rbac/groups',
        icon: PersonsLock,
        title: 'Groups',
        description:
            'Groups let you manage permissions and access for teams within your organization more efficiently.',
        permission: 'global_read_group',
    },
    {
        to: '/rbac/users',
        icon: Persons,
        title: 'Users',
        description:
            'Users are members of your organization with specific permissions that control their access and actions.',
        permission: 'global_read_user',
    },
]

export function RbacHome() {
    const navigate = useNavigate()
    const user = useCurrentUser()
    const entries = ENTRIES.filter((entry) => user.permissions.includes(entry.permission))

    return (
        <Page crumbs={[{ text: 'Access control', icon: ShieldKeyhole }]}>
            <Flex direction="column" gap="spacing-6">
                <Text variant="body-2" color="secondary">
                    Manage permissions by assigning roles to users and groups.
                </Text>
                <Flex gap="spacing-4" wrap>
                    {entries.map((entry) => (
                        <Card
                            key={entry.to}
                            view="outlined"
                            type="action"
                            className={styles.card}
                            onClick={() => navigate(entry.to)}
                        >
                            <Flex direction="column" gap="spacing-2" className={styles.cardBody}>
                                <Flex gap="spacing-2" alignItems="center">
                                    <Icon data={entry.icon} size={18} />
                                    <Text variant="subheader-2">{entry.title}</Text>
                                </Flex>
                                <Text variant="body-1" color="secondary">
                                    {entry.description}
                                </Text>
                            </Flex>
                        </Card>
                    ))}
                </Flex>
            </Flex>
        </Page>
    )
}
