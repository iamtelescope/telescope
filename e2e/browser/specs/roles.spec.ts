import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * How the permissions of a role are shown: folded in the lists, and described
 * one by one on the page of the role. On the built-in Admin role; nothing is
 * changed.
 */
const url = process.env.TELESCOPE_URL!

test('a long list of permissions is folded until asked for', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/rbac/roles?q=tlsc-admin`)

    await expect(page.getByTestId('role-link-global-tlsc-admin')).toBeVisible()
    await expect(page.getByTestId('role-link-global-tlsc-source-manager'), 'the search is on').toHaveCount(0)
    const row = page.getByTestId('roles-table').locator('tr', { has: page.getByTestId('role-link-global-tlsc-admin') })
    const more = row.getByTestId('permissions-more')
    await expect(more).toHaveText(/^show \d+ more$/)
    const hidden = Number((await more.innerText()).match(/\d+/)![0])
    const labels = row.locator('.g-label')
    const before = await labels.count()
    await more.getByRole('button').click()
    await expect(more).toHaveCount(0)
    // The label that opened the rest is gone.
    await expect(labels).toHaveCount(before - 1 + hidden)
    await expect(page, 'the click stays in the cell').toHaveURL(/\/rbac\/roles\?/)

    assertNoErrors(errors)
})

test('the page of a role says what each permission allows', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/rbac/roles/global/tlsc-admin`)

    const table = page.getByTestId('role-permissions')
    await expect(table.locator('th')).toHaveText(['Permission', 'Summary', 'Allows'])
    const cells = table.locator('tr', { hasText: 'global_create_group' }).locator('td')
    await expect(cells.nth(1)).toHaveText('Create groups')
    await expect(cells.nth(2).getByRole('listitem')).toHaveText(['Create a group'])

    assertNoErrors(errors)
})
