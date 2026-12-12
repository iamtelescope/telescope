import { expect, test, type Page } from '@playwright/test'

import { assertNoErrors, watchForErrors } from './support'

/*
 * How a person actually joins a Telescope install: an admin creates the
 * account, hands over a one-time code, and the newcomer trades that code for a
 * password on first sign-in.
 *
 * ONE test, for the same reason journey.spec.ts is one: every step consumes
 * what the step before it produced -- the code exists only on the screen that
 * created it, and it stops working the moment it is redeemed.
 *
 * The invite code never travels in a URL, so there is no link to click: the
 * newcomer types their username and the code into the ordinary login form, and
 * the server recognises the code and asks for a password instead of signing
 * them in.
 */
const url = process.env.TELESCOPE_URL!
const admin = process.env.TELESCOPE_USER!
const adminPassword = process.env.TELESCOPE_PASSWORD!

const newcomer = `invited-${Date.now().toString(36)}`
const newcomerPassword = 'p@ssword-invited-1'

async function signIn(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.getByTestId('login-submit').click()
}

test('an admin invites a user, who trades the code for a password and signs in', async ({ browser }) => {
    const adminContext = await browser.newContext()
    const newcomerContext = await browser.newContext()
    const adminPage = await adminContext.newPage()
    const newcomerPage = await newcomerContext.newPage()

    const adminErrors = watchForErrors(adminPage)
    // Two refusals this spec goes out of its way to cause: a tampered invite
    // code, and a code that has already been spent. Both are the point of the
    // steps below, and both are asserted at the end.
    const newcomerErrors = watchForErrors(newcomerPage, [/^HTTP 401 .*\/set-password$/, /^HTTP 401 .*\/login$/])

    await test.step('the admin creates the account and gets a one-time code', async () => {
        await signIn(adminPage, admin, adminPassword)
        await expect(adminPage).not.toHaveURL(/\/login/)

        await adminPage.goto(`${url}/rbac/users`)
        await adminPage.getByTestId('users-new').click()
        // By label, like every other form here: Gravity puts `qa` on the
        // wrapper span, so a test id on a TextInput cannot be typed into.
        await adminPage.getByLabel('Username').fill(newcomer)
        await adminPage.getByTestId('new-user-submit').click()

        await expect(
            adminPage.getByTestId('new-user-invite-code'),
            'the invite code is shown once, on the page that created the user',
        ).toBeVisible()
    })

    // `.locator('input')` because Gravity's `qa` lands on the wrapper span:
    // the value lives one element down.
    const inviteCode = await adminPage.getByTestId('new-user-invite-code').locator('input').inputValue()
    expect(inviteCode, 'an invite code must actually be issued').not.toEqual('')

    await test.step('the pending account is visible as such to the admin', async () => {
        await adminPage.goto(`${url}/rbac/users`)
        const row = adminPage.getByTestId('users-table').locator('tr', { hasText: newcomer })
        await expect(row, 'a user who has not redeemed their invite reads as pending').toContainText('Invite pending')
    })

    await test.step('the invite code is not a password', async () => {
        await signIn(newcomerPage, newcomer, inviteCode)
        await expect(
            newcomerPage.getByTestId('set-password-form'),
            'a valid invite code leads to the password form, not into the app',
        ).toBeVisible()
    })

    await test.step('a code that no longer works leaves a way out, not a dead end', async () => {
        await newcomerPage.evaluate(() => {
            const field = document.querySelector<HTMLInputElement>('input[name="code"]')
            if (field) {
                field.value = 'not-the-code-that-was-issued'
            }
        })
        await newcomerPage.fill('input[name="new_password"]', newcomerPassword)
        await newcomerPage.fill('input[name="confirm_password"]', newcomerPassword)
        await newcomerPage.getByTestId('set-password-submit').click()

        await expect(newcomerPage.getByTestId('set-password-dead-end')).toBeVisible()
        await expect(
            newcomerPage.getByTestId('set-password-form'),
            'a form that cannot succeed must not be offered again',
        ).toHaveCount(0)

        await newcomerPage.getByTestId('set-password-back-to-login').click()
        await expect(newcomerPage).toHaveURL(/\/login/)
    })

    await test.step('the real code buys a password, and the password signs them in', async () => {
        await signIn(newcomerPage, newcomer, inviteCode)
        await expect(newcomerPage.getByTestId('set-password-form')).toBeVisible()

        await newcomerPage.fill('input[name="new_password"]', newcomerPassword)
        await newcomerPage.fill('input[name="confirm_password"]', newcomerPassword)
        await newcomerPage.getByTestId('set-password-submit').click()

        await expect(newcomerPage, 'setting the password signs the newcomer straight in').not.toHaveURL(
            /\/(login|set-password)/,
        )
    })

    await test.step('the code is spent, the password is not', async () => {
        await newcomerPage.goto(`${url}/logout`)
        const confirmLogout = newcomerPage.getByTestId('logout-submit')
        if (await confirmLogout.isVisible().catch(() => false)) {
            await confirmLogout.click()
        }

        await signIn(newcomerPage, newcomer, inviteCode)
        await expect(newcomerPage, 'a redeemed invite code must not sign anyone in').toHaveURL(/\/login/)

        await signIn(newcomerPage, newcomer, newcomerPassword)
        await expect(newcomerPage).not.toHaveURL(/\/login/)
    })

    await test.step('the admin no longer sees them as pending', async () => {
        await adminPage.goto(`${url}/rbac/users`)
        const row = adminPage.getByTestId('users-table').locator('tr', { hasText: newcomer })
        await expect(row).not.toContainText('Invite pending')
    })

    expect(
        newcomerErrors.expected.some((entry) => entry.endsWith('/set-password')),
        'the dead-end page must be refused with 401, not served as a success',
    ).toBe(true)
    expect(
        newcomerErrors.expected.some((entry) => entry.endsWith('/login')),
        'a spent invite code must be refused at the login form',
    ).toBe(true)

    assertNoErrors(adminErrors)
    assertNoErrors(newcomerErrors)

    await adminContext.close()
    await newcomerContext.close()
})
