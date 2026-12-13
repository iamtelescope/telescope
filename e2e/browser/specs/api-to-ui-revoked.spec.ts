import { expect, test } from '@playwright/test'

import { assertNoErrors, watchForErrors } from './support'

/*
 * The second half of api-to-ui.spec.ts: the api_to_ui task has revoked, through
 * the API, the role that let the invited user see the source.
 */
const url = process.env.TELESCOPE_URL!
const source = process.env.TELESCOPE_SOURCE!
const invited = process.env.TELESCOPE_INVITED_USER!
const invitedPassword = process.env.TELESCOPE_INVITED_PASSWORD!

test('a role revoked through the API takes the source away', async ({ page }) => {
    const errors = watchForErrors(page)

    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', invited)
    await page.fill('input[name="password"]', invitedPassword)
    await page.getByTestId('login-submit').click()
    await expect(page).not.toHaveURL(/\/login/)

    await page.goto(`${url}/sources`)
    await expect(page.getByTestId('sources-table-empty')).toBeVisible()
    await expect(page.getByTestId(`source-link-${source}`)).toHaveCount(0)

    assertNoErrors(errors)
})
