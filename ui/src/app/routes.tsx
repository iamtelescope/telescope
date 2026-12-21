import type { ReactNode } from 'react'
import { createBrowserRouter, Navigate } from 'react-router-dom'

import { AppShell } from './AppShell'
import { BASE_PATH } from './basePath'
import { RequirePermission } from './RequirePermission'
import { GUARDRAILS_PAGE_PERMISSIONS } from '@/api/types'
import { ConnectionDetail } from '@/pages/connections/ConnectionDetail'
import { ConnectionEdit } from '@/pages/connections/ConnectionEdit'
import { ConnectionNew } from '@/pages/connections/ConnectionNew'
import { Connections } from '@/pages/connections/Connections'
import { RbacGroupDetail } from '@/pages/rbac/RbacGroupDetail'
import { RbacGroupEdit } from '@/pages/rbac/RbacGroupEdit'
import { RbacGroupNew } from '@/pages/rbac/RbacGroupNew'
import { RbacGroups } from '@/pages/rbac/RbacGroups'
import { RbacHome } from '@/pages/rbac/RbacHome'
import { RbacRoles } from '@/pages/rbac/RbacRoles'
import { RbacRoleDetail } from '@/pages/rbac/RbacRoleDetail'
import { RbacRoleEdit } from '@/pages/rbac/RbacRoleEdit'
import { RbacRoleNew } from '@/pages/rbac/RbacRoleNew'
import { RbacUserDetail } from '@/pages/rbac/RbacUserDetail'
import { RbacUserNew } from '@/pages/rbac/RbacUserNew'
import { RbacUsers } from '@/pages/rbac/RbacUsers'
import { SourceDetail } from '@/pages/sources/SourceDetail'
import { SourceEdit } from '@/pages/sources/SourceEdit'
import { SourceExplore } from '@/pages/sources/SourceExplore'
import { SourceNew } from '@/pages/sources/SourceNew'
import { Sources } from '@/pages/sources/Sources'
import { AuditPage } from '@/pages/audit/AuditPage'
import { GuardrailsPage } from '@/pages/guardrails/GuardrailsPage'
import { Logs } from '@/pages/logs/Logs'
import { ConsentPage } from '@/pages/oauth/ConsentPage'
import { DevicePage } from '@/pages/oauth/DevicePage'
import { ServiceAccountDetail } from '@/pages/serviceaccounts/ServiceAccountDetail'
import { ServiceAccountNew } from '@/pages/serviceaccounts/ServiceAccountNew'
import { ServiceAccounts } from '@/pages/serviceaccounts/ServiceAccounts'
import { NotFoundPage } from '@/pages/placeholders'

const rbac = (permission: string | string[], element: ReactNode) => (
    <RequirePermission permission={permission} message="You don't have permission to access this page.">
        {element}
    </RequirePermission>
)

export const router = createBrowserRouter(
    [
        // The OAuth consent screen, outside the shell: no navigation, nothing
        // but the question. The server sends this path with a no-framing policy.
        { path: '/oauth/consent', caseSensitive: true, element: <ConsentPage /> },
        { path: '/oauth/device', caseSensitive: true, element: <DevicePage /> },
        {
            path: '/',
            element: <AppShell />,
            children: [
                // /explore/<signal>/<source>. The signal segment is what the route
                // dispatches on: the log explorer, and later a SQL explorer and an
                // alerts view, are separate pages with separate bundles, not one
                // page in three modes. Having it in the path means the chunk and the
                // source can load at the same time, and the right skeleton can be
                // drawn before either arrives.
                { index: true, element: <Navigate to="/explore/logs" replace /> },
                { path: 'explore/logs', element: <Logs /> },
                { path: 'explore/logs/:sourceSlug', element: <SourceExplore /> },

                // /profile and /profile/new_api_token intentionally have no routes:
                // profile, appearance and API keys live in the settings panel opened
                // from the aside footer.

                { path: 'connections', element: <Connections /> },
                {
                    path: 'connections/-/new',
                    element: (
                        <RequirePermission
                            permission="global_create_connection"
                            message="You don't have permission to create connections."
                        >
                            <ConnectionNew />
                        </RequirePermission>
                    ),
                },
                { path: 'connections/:connectionSlug', element: <ConnectionDetail /> },
                { path: 'connections/:connectionSlug/edit', element: <ConnectionEdit /> },

                { path: 'sources', element: <Sources /> },
                {
                    path: 'sources/-/new',
                    element: (
                        <RequirePermission
                            permission="global_create_source"
                            message="You don't have permission to create sources."
                        >
                            <SourceNew />
                        </RequirePermission>
                    ),
                },
                { path: 'sources/:sourceSlug', element: <SourceDetail /> },
                { path: 'sources/:sourceSlug/edit', element: <SourceEdit /> },

                {
                    path: 'guardrails',
                    element: (
                        <RequirePermission
                            permission={GUARDRAILS_PAGE_PERMISSIONS}
                            message="You don't have permission to see the guardrails of the installation."
                        >
                            <GuardrailsPage />
                        </RequirePermission>
                    ),
                },
                {
                    path: 'audit',
                    element: (
                        <RequirePermission
                            permission="view_audit_log"
                            message="You don't have permission to read the audit log."
                        >
                            <AuditPage />
                        </RequirePermission>
                    ),
                },

                { path: 'service-accounts', element: <ServiceAccounts /> },
                {
                    path: 'service-accounts/-/new',
                    element: (
                        <RequirePermission
                            permission="global_create_service_account"
                            message="You don't have permission to create service accounts."
                        >
                            <ServiceAccountNew />
                        </RequirePermission>
                    ),
                },
                { path: 'service-accounts/:accountSlug', element: <ServiceAccountDetail /> },

                {
                    path: 'rbac',
                    element: rbac(['global_read_user', 'global_read_group', 'global_read_role'], <RbacHome />),
                },
                { path: 'rbac/users', element: rbac('global_read_user', <RbacUsers />) },
                { path: 'rbac/users/-/new', element: rbac('global_create_user', <RbacUserNew />) },
                { path: 'rbac/users/:userId', element: rbac('global_read_user', <RbacUserDetail />) },
                { path: 'rbac/groups', element: rbac('global_read_group', <RbacGroups />) },
                { path: 'rbac/groups/-/new', element: rbac('global_create_group', <RbacGroupNew />) },
                { path: 'rbac/groups/:groupSlug', element: rbac('global_read_group', <RbacGroupDetail />) },
                { path: 'rbac/groups/:groupSlug/edit', element: rbac('global_edit_group', <RbacGroupEdit />) },
                { path: 'rbac/roles', element: rbac('global_read_role', <RbacRoles />) },
                { path: 'rbac/roles/-/new', element: rbac('global_create_role', <RbacRoleNew />) },
                { path: 'rbac/roles/:roleKind/:roleSlug', element: rbac('global_read_role', <RbacRoleDetail />) },
                { path: 'rbac/roles/:roleKind/:roleSlug/edit', element: rbac('global_edit_role', <RbacRoleEdit />) },

                { path: '*', element: <NotFoundPage /> },
            ],
        },
    ],
    // The prefix Telescope is served under. Every <Link> and navigate() is
    // resolved against it; without it a subpath deployment routes to the origin
    // root on the first client-side navigation.
    { basename: BASE_PATH || undefined },
)
