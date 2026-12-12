import { useNavigate } from 'react-router-dom'
import { PersonsLock } from '@gravity-ui/icons'

import { createGroup } from '@/api/rbac'
import { Page } from '@/components/layout/Page'
import { GroupForm } from './GroupForm'

export function RbacGroupNew() {
    const navigate = useNavigate()

    return (
        <Page crumbs={[{ text: 'Groups', href: '/rbac/groups', icon: PersonsLock }, { text: 'New group' }]}>
            <GroupForm
                submitText="Create"
                onSubmit={createGroup}
                onSuccess={(response) => {
                    // Create returns { slug } -- possibly one the server built
                    // from the name -- so we land straight on the new group.
                    const slug = (response.data as { slug?: string } | undefined)?.slug
                    navigate(slug ? `/rbac/groups/${slug}` : '/rbac/groups')
                }}
                onCancel={() => navigate('/rbac/groups')}
            />
        </Page>
    )
}
