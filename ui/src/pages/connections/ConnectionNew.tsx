import { PlugConnection } from '@gravity-ui/icons'

import { Page } from '@/components/layout/Page'
import { ConnectionWizard } from './ConnectionWizard'

export function ConnectionNew() {
    return (
        <Page
            crumbs={[{ text: 'Connections', href: '/connections', icon: PlugConnection }, { text: 'New connection' }]}
        >
            <ConnectionWizard />
        </Page>
    )
}
