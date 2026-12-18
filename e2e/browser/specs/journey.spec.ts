import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, watchForErrors, pickRemoteOption } from './support'

/*
 * The whole product as one story, in order: an admin builds a connection and a
 * source through the wizards, a second user finds they can see nothing, the
 * admin grants them access, and they can see it.
 *
 * ONE test on purpose. The steps are not independent -- each needs what the one
 * before it made -- and Playwright isolates and parallelises tests, so split
 * across several they would race. An earlier version did exactly that: the
 * access checks ran alongside the wizard steps and passed only because
 * "sees nothing" is true both before and after the source exists.
 *
 * Two browser contexts rather than logging in and out repeatedly: the admin and
 * the viewer stay signed in side by side, which is both faster and closer to
 * two real people using the app at once.
 */
const url = process.env.TELESCOPE_URL!
const admin = process.env.TELESCOPE_USER!
const adminPassword = process.env.TELESCOPE_PASSWORD!
const viewer = process.env.TELESCOPE_SECOND_USER!
const viewerPassword = process.env.TELESCOPE_SECOND_PASSWORD!

const chHost = process.env.TELESCOPE_CH_HOST!
const chPort = process.env.TELESCOPE_CH_PORT!
const chUser = process.env.TELESCOPE_CH_USER!
const chPassword = process.env.TELESCOPE_CH_PASSWORD!
const database = process.env.TELESCOPE_CH_DATABASE!
const table = process.env.TELESCOPE_CH_TABLE!

const expectedRows = Number(process.env.TELESCOPE_ROWS)
const fromMs = process.env.TELESCOPE_FROM_MS!
const toMs = process.env.TELESCOPE_TO_MS!
const uniqueBody = process.env.TELESCOPE_BODY!

const connectionSlug = 'journey-clickhouse'
const connectionName = 'Journey ClickHouse'
const sourceSlug = 'journey-logs'

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
    await expect(page).not.toHaveURL(/\/login/)
}

test('an admin builds a source, then grants a second user access to it', async ({ browser }) => {
    // Separate contexts so the two sessions coexist; a shared one would sign
    // the admin out the moment the viewer signed in.
    const adminContext = await browser.newContext()
    const viewerContext = await browser.newContext()
    const adminPage = await adminContext.newPage()
    const viewerPage = await viewerContext.newPage()

    const adminErrors = watchForErrors(adminPage)
    const viewerErrors = watchForErrors(viewerPage)

    await test.step('the admin signs in', async () => {
        await signIn(adminPage, admin, adminPassword)
    })

    await test.step('the admin creates a connection', async () => {
        await adminPage.goto(`${url}/connections/-/new`)

        /*
         * Fields are reached by their label -- FormField renders a real
         * <label for>, so this checks the control is properly labelled too --
         * but SCOPED to the wizard: unscoped, `User` also matched the sidebar's
         * "Users" link.
         */
        const form = adminPage.getByTestId('connection-wizard')

        await adminPage.getByTestId('connection-kind').click()
        await adminPage.getByRole('option', { name: 'ClickHouse' }).click()

        await form.getByLabel('Host').fill(chHost)
        await form.getByLabel('Port').fill(chPort)
        await form.getByLabel('User', { exact: false }).first().fill(chUser)
        await form.getByLabel('Password', { exact: false }).first().fill(chPassword)
        await adminPage.getByTestId('connection-wizard-next').click()

        await form.getByLabel('Name').fill(connectionName)
        // The slug follows the name until touched; set it so the rest of the
        // flow can address the connection by a known path.
        await form.getByLabel('Slug').fill(connectionSlug)
        await adminPage.getByTestId('connection-wizard-next').click()

        await adminPage.getByTestId('connection-wizard-submit').click()
        await expect(adminPage).toHaveURL(new RegExp(`/connections/${connectionSlug}$`))
    })

    await test.step('the admin creates a source on it', async () => {
        await adminPage.goto(`${url}/sources/-/new`)
        const form = adminPage.getByTestId('source-wizard')

        await adminPage.getByTestId('source-connection').click()
        await adminPage.getByRole('option', { name: connectionName }).click()

        await adminPage.getByTestId('source-database').click()
        await pickRemoteOption(adminPage, database)
        await adminPage.getByTestId('source-table').click()
        await pickRemoteOption(adminPage, table)
        await expect(form.getByTestId('source-table')).toContainText(table)
        await adminPage.getByTestId('source-wizard-next').click()

        // The columns step loads the table's schema on arrival; waiting for a
        // column is waiting for that fetch without guessing at a duration.
        await expect(adminPage.getByText('Timestamp').first()).toBeVisible({ timeout: 30_000 })
        await adminPage.getByTestId('source-wizard-next').click()

        // Settings. Both are required and neither has a default.
        await adminPage.getByTestId('source-time-column').click()
        await adminPage.getByRole('option', { name: 'Timestamp', exact: true }).click()

        // A FlyQL editor, not an input: a transparent textarea under a
        // highlight layer, so click and type rather than fill.
        await adminPage.getByTestId('source-default-columns').click()
        await adminPage.keyboard.type('Timestamp, Body')
        // Its suggestion panel would otherwise sit over the Next button.
        await adminPage.keyboard.press('Escape')
        await adminPage.getByTestId('source-wizard-next').click()

        await form.getByLabel('Name').fill('Journey Logs')
        await form.getByLabel('Slug').fill(sourceSlug)
        await adminPage.getByTestId('source-wizard-next').click()

        await adminPage.getByTestId('source-wizard-submit').click()
        await expect(adminPage).toHaveURL(new RegExp(`/sources/${sourceSlug}$`))
    })

    await test.step('the admin can read the seeded rows through it', async () => {
        // Seeded straight into ClickHouse before the browser started, so finding
        // them here proves the whole chain the UI just built.
        await adminPage.goto(`${url}/explore/logs/${sourceSlug}?from=${fromMs}&to=${toMs}`)

        const rows = adminPage.getByTestId('explorer-table').locator('[data-qa^="table-row-"]')
        await expect(rows).toHaveCount(expectedRows, { timeout: 30_000 })
        await expect(adminPage.getByText(uniqueBody).first()).toBeVisible()
    })

    await test.step('the second user signs in and can see nothing', async () => {
        await signIn(viewerPage, viewer, viewerPassword)
        await expect(viewerPage.getByTestId('nav-logs')).toBeVisible()

        /*
         * The source exists by now -- the admin just made it -- so an empty list
         * here is the RBAC filter working, not a race with setup. That
         * distinction is why this is one ordered test.
         */
        await viewerPage.goto(`${url}/sources`)
        await expect(
            viewerPage.getByTestId('sources-table-empty'),
            'a user with no bindings must see an empty source list',
        ).toBeVisible()

        // Administration is gated on a permission they do not have. The missing
        // nav item is the visible half; the route guard is the half that counts,
        // since a hidden link is only a suggestion.
        await expect(viewerPage.getByTestId('nav-users')).toHaveCount(0)
        await viewerPage.goto(`${url}/rbac/users`)
        await expect(
            viewerPage.getByTestId('users-table'),
            'a non-admin reaching /rbac/users directly must not get the table',
        ).toHaveCount(0)
    })

    await test.step('the admin grants them access to the source', async () => {
        await adminPage.goto(`${url}/sources/${sourceSlug}?tab=access`)

        await adminPage.getByTestId('user-subject').click()
        await adminPage.getByRole('option', { name: viewer, exact: true }).click()
        // Close the subject list before opening the role one: Gravity leaves the
        // popup in the tree, so two open lists make an option name ambiguous.
        await adminPage.keyboard.press('Escape')

        await adminPage.getByTestId('user-role').click()
        // An option reads "Viewer tlsc-viewer"; the slug is what tells a built-in role from a custom one.
        await adminPage.getByRole('option').filter({ hasText: 'tlsc-viewer' }).click()

        await adminPage.getByTestId('user-grant').click()

        // The binding is listed, which is the app confirming the write rather
        // than the test assuming it.
        await expect(adminPage.getByTestId('user-bindings').getByText(viewer).first()).toBeVisible({
            timeout: 30_000,
        })
    })

    await test.step('the second user can now see the source', async () => {
        await viewerPage.goto(`${url}/sources`)
        await expect(
            viewerPage.getByTestId(`source-link-${sourceSlug}`),
            'the granted source must appear for the second user',
        ).toBeVisible({ timeout: 30_000 })
    })

    await test.step('the second user signs out', async () => {
        /*
         * Through the real flow: the popover's control navigates to /logout,
         * which is a CONFIRMATION page -- only the POST from its form ends the
         * session. Driving GET /logout directly left the user signed in.
         */
        await viewerPage.getByTestId('open-user').click()
        await viewerPage.getByTestId('logout').click()
        await viewerPage.getByTestId('logout-submit').click()

        await viewerPage.goto(`${url}/sources`)
        await expect(viewerPage, 'a signed-out user must land on login').toHaveURL(/\/login/)
    })

    assertNoErrors(adminErrors)
    assertNoErrors(viewerErrors)

    await adminContext.close()
    await viewerContext.close()
})

test('signup closes once an admin exists', async ({ page }) => {
    /*
     * A security property, not a cosmetic one: /signup creates an ADMIN, so it
     * must stop being usable the moment one exists.
     */
    const errors = watchForErrors(page)

    const response = await page.goto(`${url}/signup`)

    // 403, not 200: the server refuses the route and renders the disabled page
    // as the body of that refusal. A 200 would mean signup had quietly reopened.
    expect(response?.status(), '/signup must be refused once an admin exists').toBe(403)
    await expect(page.getByTestId('signup-form')).toHaveCount(0)

    // That expected 403 is this page's own response, so it is not a fault.
    errors.consoleErrors = errors.consoleErrors.filter((entry) => !entry.endsWith('/signup'))
    assertNoErrors(errors)
})
