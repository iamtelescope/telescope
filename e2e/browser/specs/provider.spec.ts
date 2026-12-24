import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * Where a person signs in, as the members of a group and the page of the user
 * show it. No GitHub answers in a test, so the provider is changed in the
 * answer of the server; that the server stores the login is covered by its own
 * integration tests.
 */
const url = process.env.TELESCOPE_URL!
const username = process.env.TELESCOPE_USER!

test('the members of a group show where each one signs in, a GitHub one with a link', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/rbac/groups/admins`)
    const row = page.locator('tr', { has: page.getByTestId(`user-link-${username}`) })
    await expect(row.getByTestId('provider')).toHaveText('Local')
    await expect(row.getByTestId('provider-profile')).toHaveCount(0)

    await page.route(/\/ui\/v1\/rbac\/groups\/admins\/members/, async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        for (const item of body.data.items) {
            Object.assign(item, { provider: 'github', provider_login: 'octo-cat' })
        }
        await route.fulfill({ response, json: body })
    })
    await page.reload()
    const profile = row.getByTestId('provider-profile')
    await expect(profile).toHaveText('octo-cat')
    await expect(profile).toHaveAttribute('href', 'https://github.com/octo-cat')
    await expect(profile).toHaveAttribute('target', '_blank')

    assertNoErrors(errors)
})

test('a reader who may not see users gets no provider of the members', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.route('**/ui/v1/auth/whoami', async (route) => {
        const response = await route.fetch()
        const body = await response.text()
        await route.fulfill({ response, body: body.replace('"global_read_user"', '"not_a_permission"') })
    })
    await page.goto(`${url}/rbac/groups/admins`)
    await expect(page.getByTestId(`user-link-${username}`)).toBeVisible()
    await expect(page.getByRole('columnheader', { name: 'Last login' })).toBeVisible()
    await expect(page.getByRole('columnheader', { name: 'Provider' })).toHaveCount(0)
    await expect(page.getByTestId('provider')).toHaveCount(0)

    assertNoErrors(errors)
})

test('a GitHub user with no known login has no link', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.route(new RegExp(`/ui/v1/rbac/users/${username}$`), async (route) => {
        const response = await route.fetch()
        const body = await response.json()
        Object.assign(body.data, { provider: 'github' })
        await route.fulfill({ response, json: body })
    })
    await page.goto(`${url}/rbac/users/${username}`)
    await expect(page.getByTestId('provider')).toHaveText('GitHub')
    await expect(page.getByTestId('provider-profile')).toHaveCount(0)

    assertNoErrors(errors)
})
