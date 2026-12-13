import { Database } from '@gravity-ui/icons'

import { Page } from '@/components/layout/Page'
import { SourceWizard } from './SourceWizard'

export function SourceNew() {
    return (
        <Page crumbs={[{ text: 'Sources', href: '/sources', icon: Database }, { text: 'New source' }]}>
            <SourceWizard />
        </Page>
    )
}
