import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * What the public gRPC API wrote, read by the UI. The api_to_ui task makes
 * everything here through the API and passes it in; nothing here creates it,
 * so these specs run only from that task.
 *
 * Serial: the invited user signs in with the password an earlier test sets.
 */
test.describe.configure({ mode: 'serial' })

const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const sourceName = process.env.TELESCOPE_SOURCE_NAME!
const view = process.env.TELESCOPE_VIEW!
const viewColumns = process.env.TELESCOPE_VIEW_COLUMNS!
const viewQuery = process.env.TELESCOPE_VIEW_QUERY!
const invited = process.env.TELESCOPE_INVITED_USER!
const inviteCode = process.env.TELESCOPE_INVITE_CODE!
const invitedPassword = process.env.TELESCOPE_INVITED_PASSWORD!
const group = process.env.TELESCOPE_GROUP!
const managedGroup = process.env.TELESCOPE_MANAGED_GROUP!
const unmanagedGroup = process.env.TELESCOPE_UNMANAGED_GROUP!
const revokeGroups = process.env.TELESCOPE_REVOKE_GROUPS!
const rolesUser = process.env.TELESCOPE_ROLES_USER!
const account = process.env.TELESCOPE_ACCOUNT!
const accountDescription = process.env.TELESCOPE_ACCOUNT_DESCRIPTION!
// What QueryService returned for the view, read by the task with the Go client.
const apiTimes: number[] = JSON.parse(process.env.TELESCOPE_API_TIMES!)
const apiParts: unknown[] = JSON.parse(process.env.TELESCOPE_API_PARTS!)
const apiTotal = Number(process.env.TELESCOPE_API_TOTAL!)

function posted(page: Page, path: string) {
    return page.waitForRequest((r) => r.method() === 'POST' && new URL(r.url()).pathname === path)
}

function answered(page: Page, path: string) {
    return page.waitForResponse((r) => r.request().method() === 'POST' && new URL(r.url()).pathname === path)
}

// Order-free: rows that share a timestamp may come in any order on either path.
function canonical(values: unknown[]) {
    return values.map((v) => JSON.stringify(v)).sort()
}

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

test('a view saved through the API opens in the explorer as it was saved', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/explore/logs/${source}?view=${encodeURIComponent(view)}`)
    // The source runs on open, and until that run ends the same button is Cancel.
    await expect(page.getByTestId('explorer-table')).toBeVisible()
    await expect(page.getByTestId('explorer-execute')).toHaveText('Execute')
    await expect(page.getByTestId('managed-label')).toHaveText('managed by terraform')
    const data = posted(page, `/ui/v1/sources/${source}/data`)
    const graph = posted(page, `/ui/v1/sources/${source}/graph-data`)
    const dataAnswer = answered(page, `/ui/v1/sources/${source}/data`)
    const graphAnswer = answered(page, `/ui/v1/sources/${source}/graph-data`)
    await page.getByTestId('explorer-execute').click()

    const dataBody = (await data).postDataJSON()
    expect(dataBody.columns, 'the columns run exactly as saved, commas inside the transformer kept').toBe(viewColumns)
    expect(dataBody.query).toBe(viewQuery)

    const graphBody = (await graph).postDataJSON()
    expect(graphBody.group_by, 'an empty grouping stays empty, not the severity column').toBe('')

    const dataJson = await (await dataAnswer).json()
    const shown: number[] = dataJson.data.rows.map((r: { time: { unixtime: number } }) => r.time.unixtime)
    expect(
        [...shown].sort((a, b) => a - b),
        'the explorer reads the rows QueryLogs returns for the view',
    ).toEqual([...apiTimes].sort((a, b) => a - b))
    expect((await (await graphAnswer).json()).data.total, 'and counts what QueryHistogram counts').toBe(apiTotal)

    const rows = page.getByTestId('explorer-table').locator('[data-qa^="table-row-"]')
    await expect(rows).toHaveCount(apiTimes.length)
    const cells = await rows.locator('td:last-child pre').allInnerTexts()
    expect(
        canonical(cells.map((text) => JSON.parse(text))),
        'the browser splits each body into the same parts as the server',
    ).toEqual(canonical(apiParts))

    assertNoErrors(errors)
})

test('a user created through the API trades the invite code for a password', async ({ page }) => {
    const errors = watchForErrors(page)

    await signIn(page, invited, inviteCode)
    await expect(
        page.getByTestId('set-password-form'),
        'the code from the API response is a valid invite',
    ).toBeVisible()

    await page.fill('input[name="new_password"]', invitedPassword)
    await page.fill('input[name="confirm_password"]', invitedPassword)
    await page.getByTestId('set-password-submit').click()
    await expect(page, 'setting the password signs the user in').not.toHaveURL(/\/(login|set-password)/)

    assertNoErrors(errors)
})

test('a role granted through the API to a group lets its member see the source', async ({ page }) => {
    const errors = watchForErrors(page)

    await signIn(page, invited, invitedPassword)
    await expect(page).not.toHaveURL(/\/login/)
    await page.goto(`${url}/sources`)
    await expect(page.getByTestId(`source-link-${source}`)).toBeVisible()

    assertNoErrors(errors)
})

test('a group made through the API shows its member', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/rbac/groups/${group}`)
    await expect(page.getByTestId(`user-link-${invited}`)).toBeVisible()

    assertNoErrors(errors)
})

test('a group that Terraform manages says so, and is deleted only after a second yes', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/rbac/groups?q=${managedGroup}`)
    const listed = page.locator('tr', { has: page.getByTestId(`group-link-${managedGroup}`) })
    await expect(listed.getByTestId('managed-label')).toHaveText('terraform')

    await page.goto(`${url}/rbac/groups/${managedGroup}`)
    await expect(page.getByTestId('managed-alert')).toContainText('Managed by terraform')

    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByTestId('confirm-dialog-confirm').click()
    const question = page.getByTestId('managed-dialog')
    await expect(question).toContainText('terraform')
    await page.getByTestId('managed-dialog-cancel').click()
    await expect(question).toBeHidden()
    await expect(page).toHaveURL(new RegExp(`/rbac/groups/${managedGroup}$`))
    await expect(page.locator('.g-toast').filter({ hasText: 'managed by' })).toHaveCount(0)

    await page.getByTestId('confirm-dialog-confirm').click()
    await page.getByTestId('managed-dialog-confirm').click()
    await expect(page).toHaveURL(/\/rbac\/groups$/)

    assertNoErrors(errors)
})

test('a guardrail override that Terraform manages says so in its row and in its dialog', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/sources/${source}?tab=guardrails`)
    const row = page.locator('tr', { has: page.getByTestId(`override-row-${invited}`) })
    await expect(row.getByTestId('managed-label')).toHaveText('terraform')
    await row.getByTestId(`override-edit-${invited}`).click()
    await expect(page.getByRole('dialog').getByTestId('managed-alert')).toContainText('Managed by terraform')

    assertNoErrors(errors)
})

test('a revoke of several bindings stopped at a managed one shows what was revoked', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/sources/${source}?tab=access`)

    const groups = page.getByTestId('group-bindings')
    await groups.getByTestId('group-bindings-filter').locator('input').fill(revokeGroups)
    const plain = groups.locator('tr', { hasText: `${revokeGroups}-a` })
    const managed = groups.locator('tr', { hasText: `${revokeGroups}-b` })
    await expect(managed.getByTestId('managed-label')).toHaveText('terraform')
    await expect(plain).toHaveCount(1)
    await expect(plain.getByTestId('managed-label')).toHaveCount(0)
    await plain.getByRole('checkbox').check()
    await managed.getByRole('checkbox').check()
    await groups.getByRole('button', { name: 'Revoke', exact: true }).click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(page.getByTestId('managed-dialog')).toContainText('terraform')
    await page.getByTestId('managed-dialog-cancel').click()

    await expect(page.locator('.g-toast').filter({ hasText: 'Revoked 1 of 2 bindings' })).toBeVisible()
    await expect(plain).toHaveCount(0)
    await expect(managed).toHaveCount(1)

    assertNoErrors(errors)
})

for (const { what, path, section } of [
    { what: 'user', path: `/rbac/users/${rolesUser}`, section: 'user-global-roles' },
    { what: 'group', path: `/rbac/groups/${revokeGroups}-a`, section: 'group-global-roles' },
]) {
    test(`a revoke of several global roles of a ${what} stopped at a managed one shows what was revoked`, async ({
        page,
    }) => {
        const errors = watchForErrors(page)
        await login(page)
        await page.goto(`${url}${path}`)

        const roles = page.getByTestId(section)
        const plain = roles.locator('tr', { hasText: 'tlsc-auditor' })
        const managed = roles.locator('tr', { hasText: 'tlsc-source-manager' })
        await expect(managed.getByTestId('managed-label')).toHaveText('terraform')
        await expect(plain).toHaveCount(1)
        await expect(plain.getByTestId('managed-label')).toHaveCount(0)
        await plain.getByRole('checkbox').check()
        await managed.getByRole('checkbox').check()
        await roles.getByRole('button', { name: 'Revoke 2 roles', exact: true }).click()
        await page.getByTestId('confirm-dialog-confirm').click()
        await expect(page.getByTestId('managed-dialog')).toContainText('terraform')
        await page.getByTestId('managed-dialog-cancel').click()

        await expect(page.locator('.g-toast').filter({ hasText: 'Revoked 1 of 2 roles' })).toBeVisible()
        await expect(plain).toHaveCount(0)
        await expect(managed).toHaveCount(1)

        assertNoErrors(errors)
    })
}

test('a service account made through the API shows its description and its role', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/service-accounts/${account}`)
    await expect(page.getByTestId('service-account-common')).toContainText(accountDescription)

    await page.goto(`${url}/service-accounts/${account}?tab=roles`)
    const table = page.getByTestId('service-account-grants-table')
    const row = table.locator('tr', { hasText: sourceName })
    await expect(row).toContainText('viewer')
    await expect(row.getByTestId('managed-label')).toHaveText('terraform')

    // A global role has no object of its own, so this tab is where it is
    // granted to the account, and taken back.
    await page.getByTestId('service-account-global-role').click()
    await page.getByRole('option').filter({ hasText: 'tlsc-source-manager' }).click()
    await page.getByTestId('service-account-global-role-grant').click()
    const globalRow = table.locator('tr', { hasText: 'tlsc-source-manager' })
    await expect(globalRow).toContainText('Global')

    await globalRow.getByTestId('service-account-global-role-revoke').click()
    await page.getByRole('button', { name: 'Revoke', exact: true }).last().click()
    await expect(globalRow).toHaveCount(0)

    assertNoErrors(errors)
})

test('a group is taken from Terraform on its page, and is then changed without a question', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/rbac/groups/${unmanagedGroup}`)
    await page.getByTestId('managed-remove').click()
    const confirm = page.getByTestId('confirm-dialog')
    await expect(confirm).toContainText('terraform state rm')
    await page.getByTestId('confirm-dialog-cancel').click()
    await expect(page.getByTestId('managed-alert')).toBeVisible()

    // An object with old settings is refused on fields that no form shows here.
    const path = `**/ui/v1/rbac/groups/${unmanagedGroup}/unmanage`
    const refusal = { result: false, fields: { port: 'must be set' }, columns: {}, non_field: ['the settings are old'] }
    await page.route(path, (route) =>
        route.fulfill({ json: { result: true, errors: [], messages: [], validation: refusal } }),
    )
    await page.getByTestId('managed-remove').click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(page.getByTestId('unmanage-refused')).toContainText('the settings are old')
    await expect(page.getByTestId('unmanage-refused')).toContainText('port: must be set')
    await page.getByTestId('confirm-dialog-cancel').click()
    await expect(page.getByTestId('managed-alert'), 'the label is still there').toBeVisible()
    await page.unroute(path)

    await page.getByTestId('managed-remove').click()
    await expect(page.getByTestId('unmanage-refused'), 'the old answer is gone').toHaveCount(0)
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(page.getByTestId('managed-alert')).toHaveCount(0)
    await page.reload()
    await expect(page.getByRole('button', { name: 'Delete' })).toBeEnabled()
    await expect(page.getByTestId('managed-alert')).toHaveCount(0)

    await page.getByRole('button', { name: 'Delete' }).click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(page).toHaveURL(/\/rbac\/groups$/)
    await expect(page.getByTestId('managed-dialog')).toHaveCount(0)

    assertNoErrors(errors)
})

test('an override is taken from Terraform in its dialog, which stays open', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/sources/${source}?tab=guardrails`)
    const row = page.locator('tr', { has: page.getByTestId(`override-row-${invited}`) })
    await row.getByTestId(`override-edit-${invited}`).click()
    const dialog = page.getByTestId('override-dialog')
    await dialog.getByTestId('managed-remove').click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(dialog.getByTestId('managed-alert')).toHaveCount(0)
    await expect(dialog).toBeVisible()
    await expect(row.getByTestId('managed-label')).toHaveCount(0)

    assertNoErrors(errors)
})

for (const { what, path, section, text } of [
    { what: 'a source', path: `/sources/${source}?tab=access`, section: 'group-bindings', text: `${revokeGroups}-b` },
    { what: 'a user', path: `/rbac/users/${rolesUser}`, section: 'user-global-roles', text: 'tlsc-source-manager' },
    {
        what: 'a group',
        path: `/rbac/groups/${revokeGroups}-a`,
        section: 'group-global-roles',
        text: 'tlsc-source-manager',
    },
]) {
    test(`a role binding of ${what} is taken from Terraform in its row, and stays granted`, async ({ page }) => {
        const errors = watchForErrors(page)
        await login(page)
        await page.goto(`${url}${path}`)

        const row = page.getByTestId(section).locator('tr', { hasText: text })
        await row.getByTestId('managed-remove-row').click()
        await expect(page.getByTestId('confirm-dialog')).toContainText('role binding')
        await page.getByTestId('confirm-dialog-confirm').click()
        await expect(row.getByTestId('managed-label')).toHaveCount(0)
        await expect(row).toHaveCount(1)

        assertNoErrors(errors)
    })
}

test('a saved view is taken from Terraform in its form', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)

    await page.goto(`${url}/explore/logs/${source}?view=${encodeURIComponent(view)}`)
    await expect(page.getByTestId('explorer-table')).toBeVisible()
    await page.getByTestId('saved-views-menu').click()
    await page.getByRole('menuitem', { name: 'Edit view' }).click()
    await page.getByTestId('managed-remove').click()
    await page.getByTestId('confirm-dialog-confirm').click()
    await expect(page.getByTestId('managed-alert')).toHaveCount(0)
    await expect(page.getByTestId('saved-view-scope')).toBeVisible()
    await expect(page.getByTestId('managed-label')).toHaveCount(0)

    assertNoErrors(errors)
})
