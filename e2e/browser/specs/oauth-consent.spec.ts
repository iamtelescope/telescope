import { expect, test, type Page, type Route } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * The consent screen of the OAuth server: what a person sees when an MCP client
 * asks for access, and what the screen sends when they answer.
 *
 * The `/ui/v1/oauth` answers are stubbed, so that the form can be put in each
 * of its states: a set with a missing permission, a refused field, a request
 * that is gone. The flow with nothing stubbed -- sign-in, consent, code,
 * exchange, refresh, revoke -- is oauth-flow.spec.ts. What is here is the page:
 * that it shows who asks and where the answer goes, that switching sets cannot
 * carry a choice along, and that it sends the browser on.
 */
const url = process.env.TELESCOPE_URL!

const REQUEST = 'req-under-test'
const CALLBACK = 'http://127.0.0.1:53999/callback'

const permission = (kind: string, name: string, description: string, extra: Record<string, boolean> = {}) => ({
    kind,
    name,
    description,
    dangerous: false,
    optional: false,
    missing: false,
    ...extra,
})

const consent = {
    request: {
        id: REQUEST,
        client_id: 'telescope-mcp',
        client_name: 'Local MCP client',
        builtin: true,
        redirect_uri: CALLBACK,
        expires_at: new Date(Date.now() + 600_000).toISOString(),
    },
    sets: [
        {
            name: 'explore',
            needs_until: false,
            picks_sources: true,
            permissions: [
                permission('source', 'read', 'See the source and its fields'),
                permission('source', 'use', 'Search the logs of the source'),
            ],
        },
        {
            name: 'manage',
            needs_until: true,
            picks_sources: false,
            permissions: [
                permission('source', 'read', 'See the source and its fields'),
                permission('source', 'edit', 'Change the source', { dangerous: true }),
                permission('source', 'raw_query', 'Run SQL as the account of the connection', {
                    dangerous: true,
                    optional: true,
                }),
                permission('connection', 'read', 'See the connection'),
                permission('global', 'global_create_source', 'Create sources', { missing: true }),
            ],
        },
    ],
    manage_default_ttl_seconds: 86_400,
    manage_max_ttl_seconds: 2_592_000,
}

const envelope = (data: unknown, extra: Record<string, unknown> = {}) => ({
    result: true,
    data,
    errors: [],
    messages: [],
    validation: { result: true, fields: {}, columns: {}, non_field: [] },
    ...extra,
})

const json = (route: Route, body: unknown) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(body) })

async function stubRequest(page: Page, body: unknown) {
    await page.route(`**/ui/v1/oauth/requests/${REQUEST}`, (route) => json(route, body))
}

test.describe('the OAuth consent screen', () => {
    test('shows who asks, and sends the chosen set on', async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await stubRequest(page, envelope(consent))

        const sent: Record<string, unknown>[] = []
        await page.route(`**/ui/v1/oauth/requests/${REQUEST}/approve`, (route) => {
            sent.push(route.request().postDataJSON())
            return json(route, envelope({ redirect: `${CALLBACK}?code=the-code&state=the-state` }))
        })
        // Nothing listens on the client's address here; the page that would be
        // the client's is stood in for.
        await page.route(`${CALLBACK}**`, (route) =>
            route.fulfill({ status: 200, contentType: 'text/html', body: '<p>client</p>' }),
        )

        await page.goto(`${url}/oauth/consent?request=${REQUEST}`)

        await test.step('the page stands alone and says who asks', async () => {
            await expect(page.getByTestId('consent-client')).toContainText('A local program')
            await expect(
                page.getByTestId('consent-redirect'),
                'the whole address the answer goes to, not a shortened one',
            ).toHaveText(CALLBACK)
            await expect(page.locator('.gn-aside-header'), 'no app navigation on the consent screen').toHaveCount(0)
        })

        await test.step('the first set is the narrow one, with no raw SQL on offer', async () => {
            await expect(page.getByTestId('consent-permission-use')).toBeVisible()
            await expect(page.getByTestId('consent-permission-edit')).toHaveCount(0)
            await expect(page.getByTestId('consent-raw-query')).toHaveCount(0)
            await expect(page.getByTestId('consent-until')).toContainText('No end')
        })

        await test.step('narrowed to no source, it cannot be sent', async () => {
            await page.getByTestId('consent-sources').getByRole('radio', { name: 'Chosen sources' }).check()
            await expect(page.getByTestId('consent-approve')).toBeDisabled()
            await page.getByTestId('consent-sources').getByRole('radio', { name: 'All sources' }).check()
            await expect(page.getByTestId('consent-approve')).toBeEnabled()
        })

        await test.step('the wide set marks what is dangerous and what the reader lacks', async () => {
            await page
                .getByTestId('consent-set')
                .getByRole('radio', { name: /^Manage/ })
                .check()
            await expect(page.getByTestId('consent-permission-edit')).toContainText('Dangerous')
            await expect(page.getByTestId('consent-permission-global_create_source')).toContainText(
                'You do not have it',
            )
            await expect(page.getByTestId('consent-raw-query').getByRole('checkbox')).not.toBeChecked()
            await expect(
                page.getByTestId('consent-until'),
                'a set that needs an end starts on the default, and offers no "no end"',
            ).toContainText('24 hours')
        })

        await test.step('raw SQL does not survive a change of set', async () => {
            await page.getByTestId('consent-raw-query').getByRole('checkbox').check()
            await expect(page.getByTestId('consent-raw-query').getByRole('checkbox')).toBeChecked()
            await page
                .getByTestId('consent-set')
                .getByRole('radio', { name: /^Explore/ })
                .check()
            await page
                .getByTestId('consent-set')
                .getByRole('radio', { name: /^Manage/ })
                .check()
            await expect(page.getByTestId('consent-raw-query').getByRole('checkbox')).not.toBeChecked()
        })

        await test.step('allowing sends the set and goes to the client', async () => {
            await page.getByTestId('consent-approve').click()
            await expect(page).toHaveURL(`${CALLBACK}?code=the-code&state=the-state`)
            expect(sent).toHaveLength(1)
            expect(sent[0]).toMatchObject({ set: 'manage', raw_query: false, sources: [] })
            const until = Date.parse(String(sent[0].until))
            expect(until - Date.now(), 'the end of access is the chosen day, held a minute short').toBeGreaterThan(
                23 * 3600_000,
            )
            expect(until - Date.now()).toBeLessThan(24 * 3600_000)
        })

        assertNoErrors(errors)
    })

    test('a refusal of a field is shown on the field', async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await stubRequest(page, envelope(consent))
        await page.route(`**/ui/v1/oauth/requests/${REQUEST}/approve`, (route) =>
            json(
                route,
                envelope(null, {
                    validation: {
                        result: false,
                        fields: { until: 'must not be later than 720h from now' },
                        columns: {},
                        non_field: [],
                    },
                }),
            ),
        )

        await page.goto(`${url}/oauth/consent?request=${REQUEST}`)
        await page.getByTestId('consent-approve').click()

        await expect(page.getByTestId('consent-until')).toContainText('must not be later than 720h from now')
        await expect(page, 'a refused form stays where it is').toHaveURL(/\/oauth\/consent/)
        await expect(page.getByTestId('consent-approve')).toBeEnabled()
        assertNoErrors(errors)
    })

    test('denying goes to the client too', async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await stubRequest(page, envelope(consent))
        await page.route(`**/ui/v1/oauth/requests/${REQUEST}/deny`, (route) =>
            json(route, envelope({ redirect: `${CALLBACK}?error=access_denied&state=the-state` })),
        )
        await page.route(`${CALLBACK}**`, (route) =>
            route.fulfill({ status: 200, contentType: 'text/html', body: '<p>client</p>' }),
        )

        await page.goto(`${url}/oauth/consent?request=${REQUEST}`)
        await page.getByTestId('consent-deny').click()

        await expect(page).toHaveURL(`${CALLBACK}?error=access_denied&state=the-state`)
        assertNoErrors(errors)
    })

    test('a request that is not open shows why, and no form', async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        // Not stubbed: the real server answers, and with OAuth off or the
        // request unknown the answer is a refusal either way.
        await page.goto(`${url}/oauth/consent?request=no-such-request`)

        await expect(page.getByTestId('consent-closed')).toBeVisible()
        await expect(page.getByTestId('consent-approve')).toHaveCount(0)
        await expect(page.getByTestId('consent-deny')).toHaveCount(0)
        assertNoErrors(errors)
    })

    test('without a request there is nothing to load', async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await page.goto(`${url}/oauth/consent`)

        await expect(page.getByTestId('consent-closed')).toContainText('Start the connection from the client again')
        assertNoErrors(errors)
    })
})
