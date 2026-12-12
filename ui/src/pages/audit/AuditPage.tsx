import { ClockArrowRotateLeft } from '@gravity-ui/icons'

import { listAuditEvents } from '@/api/audit'
import { AuditLog } from '@/audit/AuditLog'
import { Page } from '@/components/layout/Page'

/** The whole audit log, for administrators and auditors behind view_audit_log. */
export function AuditPage() {
    return (
        <Page crumbs={[{ text: 'Audit log', icon: ClockArrowRotateLeft }]}>
            <AuditLog loader={listAuditEvents} qa="audit-log" />
        </Page>
    )
}
