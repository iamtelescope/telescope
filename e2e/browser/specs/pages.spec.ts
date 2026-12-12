import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * Opens every page in the app once and checks it actually rendered.
 *
 * The browser counterpart of ui_smoke, and it catches a different class of
 * failure: ui_smoke proves an endpoint answers, this proves the page built from
 * that answer mounts without throwing. The explorer crash that started this file
 * -- a TypeError inside a useMemo -- returned HTTP 200 from every endpoint
 * involved.
 *
 * Each route names a landmark that only exists when the page has really
 * rendered, rather than asserting on the URL or on the shell, both of which
 * survive the route below them blowing up.
 */
const source = process.env.TELESCOPE_SOURCE!
const connection = process.env.TELESCOPE_CONNECTION!
const username = process.env.TELESCOPE_USER!

interface Route {
    name: string
    path: string
    /** A data-qa that appears only once this page's own content is up. */
    landmark?: string
    /** Visible text, for pages whose landmark is a heading rather than a mark. */
    text?: string
}

const routes: Route[] = [
    // Explore
    { name: 'logs picker', path: '/explore/logs', landmark: 'logs-table' },
    { name: 'explorer', path: `/explore/logs/${source}`, landmark: 'explorer' },

    // Connections
    { name: 'connections list', path: '/connections', landmark: 'connections-table' },
    { name: 'connection create', path: '/connections/-/new', landmark: 'connection-wizard-next' },
    { name: 'connection detail', path: `/connections/${connection}`, landmark: 'connection-edit' },
    { name: 'connection access control', path: `/connections/${connection}?tab=access`, text: 'Users' },
    { name: 'connection limits', path: `/connections/${connection}?tab=guardrails`, landmark: 'guardrails-summary' },
    { name: 'connection edit', path: `/connections/${connection}/edit`, landmark: 'connection-wizard-next' },
    { name: 'connection history', path: `/connections/${connection}?tab=history`, landmark: 'history-table' },

    // Sources
    { name: 'sources list', path: '/sources', landmark: 'sources-table' },
    { name: 'source create', path: '/sources/-/new', landmark: 'source-wizard-next' },
    { name: 'source detail', path: `/sources/${source}`, landmark: 'source-edit' },
    { name: 'source access control', path: `/sources/${source}?tab=access`, text: 'Users' },
    { name: 'source limits', path: `/sources/${source}?tab=guardrails`, landmark: 'guardrails-overrides' },
    { name: 'source edit', path: `/sources/${source}/edit`, landmark: 'source-wizard-next' },
    { name: 'source history', path: `/sources/${source}?tab=history`, landmark: 'history-table' },

    // Limits
    { name: 'guardrails', path: '/guardrails', landmark: 'guardrails-configured-table' },
    { name: 'guardrails in use', path: '/guardrails?tab=usage', landmark: 'guardrail-usage-table' },
    { name: 'guardrails system', path: '/guardrails?tab=system', landmark: 'system-overrides' },
    { name: 'audit log', path: '/audit', landmark: 'audit-log-table' },

    // RBAC
    { name: 'rbac home', path: '/rbac', text: 'Users' },
    { name: 'rbac users', path: '/rbac/users', landmark: 'users-table' },
    {
        name: 'rbac user limits',
        path: `/rbac/users/${username}?tab=guardrails`,
        landmark: 'subject-guardrail-overrides',
    },
    { name: 'rbac groups', path: '/rbac/groups', landmark: 'groups-table' },
    { name: 'rbac group create', path: '/rbac/groups/-/new', text: 'Name' },
    { name: 'rbac roles', path: '/rbac/roles', landmark: 'roles-table' },
    { name: 'rbac role', path: '/rbac/roles/source/tlsc-owner', text: 'Permissions' },
    { name: 'rbac role create', path: '/rbac/roles/-/new', text: 'Type' },
]

/*
 * React Router's fallback when a route throws. Checked explicitly because it
 * renders a perfectly healthy page containing the words -- so a landmark
 * assertion times out with "not found" instead of reporting the crash.
 */
async function assertNotCrashed(page: Page, name: string) {
    await expect(
        page.getByText('Unexpected Application Error', { exact: false }),
        `${name} rendered React Router's error boundary`,
    ).toHaveCount(0)
}

test.describe('every page renders', () => {
    // One session for the whole sweep: logging in seventeen times would triple
    // the runtime and test nothing the login spec does not already cover.
    test.beforeEach(async ({ page }) => {
        await login(page)
    })

    for (const route of routes) {
        test(route.name, async ({ page }) => {
            const errors = watchForErrors(page)

            await page.goto(route.path)
            await assertNotCrashed(page, route.name)

            if (route.landmark) {
                await expect(
                    page.getByTestId(route.landmark),
                    `${route.name} (${route.path}) never rendered [data-qa=${route.landmark}]`,
                ).toBeVisible({ timeout: 30_000 })
            }
            if (route.text) {
                await expect(
                    page.getByText(route.text, { exact: false }).first(),
                    `${route.name} (${route.path}) never rendered the text ${JSON.stringify(route.text)}`,
                ).toBeVisible({ timeout: 30_000 })
            }

            assertNoErrors(errors)
        })
    }
})

test('an unknown path renders the not-found page, not a crash', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto('/no-such-page')
    await assertNotCrashed(page, 'not-found')

    // The catch-all route is a real page; reaching it must not look like a
    // failure, and must not leave the shell in a broken state.
    await expect(page.getByText('Not found', { exact: false }).first()).toBeVisible()

    assertNoErrors(errors)
})

test('the connection form offers defaults that fit the kind', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto('/connections/-/new')

    const pick = async (kind: string) => {
        await page.getByTestId('connection-kind').click()
        await page.getByRole('option', { name: kind }).click()
    }
    const port = page.getByRole('spinbutton', { name: 'Port' })
    const https = page.getByText('HTTPS', { exact: true })

    await test.step('the ClickHouse port follows HTTPS while nobody typed one', async () => {
        await pick('ClickHouse')
        await expect(port).toHaveValue('8123')
        await https.click()
        await expect(port).toHaveValue('8443')
        await https.click()
        await expect(port).toHaveValue('8123')
    })

    await test.step('a typed port stays, also when it is the default one', async () => {
        await port.fill('9000')
        await https.click()
        await expect(port).toHaveValue('9000')
        await port.fill('8123')
        await https.click()
        await https.click()
        await expect(port).toHaveValue('8123')
    })

    await test.step('StarRocks gets its own port and no user name', async () => {
        await pick('StarRocks')
        await expect(port).toHaveValue('9030')
        await expect(page.getByRole('textbox', { name: 'User' })).toHaveValue('')
        await https.click()
        await expect(port, 'one port with and without TLS').toHaveValue('9030')
    })

    assertNoErrors(errors)
})
