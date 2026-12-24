import { listMyAuditEvents } from '@/api/audit'
import { AuditLog } from '@/audit/AuditLog'

/** One's own history: sign-ins, failed attempts under one's name, tokens, and what admins did to the account. */
export function SecurityLogSettings({ onNavigate }: { onNavigate: () => void }) {
    return <AuditLog loader={listMyAuditEvents} qa="security-log" inUrl={false} onNavigate={onNavigate} />
}
