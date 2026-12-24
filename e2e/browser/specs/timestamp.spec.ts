import { expect, test } from '@playwright/test'

import { assertNoErrors, login, watchForErrors } from './support'

/*
 * A moment is written in the reader's zone, and its tooltip says how long ago
 * it was, the same moment in UTC, and which zone the text is in.
 */
const url = process.env.TELESCOPE_URL!
const username = process.env.TELESCOPE_USER!

test.use({ timezoneId: 'Asia/Tokyo' })

const moment = '\\d{4}-\\d{2}-\\d{2} \\d{2}:\\d{2}:\\d{2}'

test('the last login says how long ago, and the tooltip gives UTC and the zone', async ({ page }) => {
    const errors = watchForErrors(page)
    await login(page)
    await page.goto(`${url}/rbac/users/${username}`)

    const lastLogin = page.getByTestId('timestamp').first()
    await expect(lastLogin).toHaveText(new RegExp(`^${moment} .+ ago$`))
    const local = (await lastLogin.innerText()).match(new RegExp(moment))![0]

    await lastLogin.hover()
    const tooltip = page.getByRole('tooltip')
    await expect(tooltip).toContainText(/ago/)
    await expect(tooltip).toContainText(`${local} Asia/Tokyo`)
    const utc = (await tooltip.innerText()).match(new RegExp(`(${moment}) UTC`))![1]
    expect(Date.parse(`${local.replace(' ', 'T')}+09:00`)).toBe(Date.parse(`${utc.replace(' ', 'T')}Z`))

    assertNoErrors(errors)
})
