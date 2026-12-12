import { expect, test, type APIRequestContext, type Page } from '@playwright/test'

import { login } from './support'

/*
 * Sign-in through an OIDC provider, against a real one: Keycloak, started by
 * the keycloak_container task with the realm of fixtures/keycloak-realm.json.
 *
 * The Telescope config (telescope_container, `keycloak: true`) lets only the
 * group telescope-users in and maps telescope-admins to the group `admins`.
 * kc-alice is in both groups; kc-bob is in none.
 *
 * ONE test: the second half takes a group away from the user the first half
 * signed in, and looks at what the next sign-in does with that.
 *
 * The names are fixed here, in the realm and in the config. Nothing computes
 * them, so a change in one place is a change in three.
 */
const url = process.env.TELESCOPE_URL!
const keycloak = 'http://telescope-e2e-keycloak:8080'
const realm = 'telescope'

async function signInThroughKeycloak(page: Page, username: string, password: string) {
    await page.goto(`${url}/login`)
    await page.getByTestId('oidc-submit-keycloak').click()
    await expect(page, 'the button leads to the provider').toHaveURL(new RegExp(`^${keycloak}/realms/${realm}/`))
    await page.fill('input[name="username"]', username)
    await page.fill('input[name="password"]', password)
    await page.locator('#kc-login').click()
}

async function whoami(page: Page): Promise<{ username: string; groups: string[] }> {
    const response = await page.request.get(`${url}/ui/v1/auth/whoami`)
    expect(response.status()).toBe(200)
    const data = (await response.json()).data
    return { username: data.username, groups: (data.groups ?? []).map((group: { slug: string }) => group.slug) }
}

// The provider's own admin API, as its administrator: the way a group is taken
// from a user there, which Telescope must then follow.
async function leaveGroup(request: APIRequestContext, username: string, group: string) {
    const token = await request.post(`${keycloak}/realms/master/protocol/openid-connect/token`, {
        form: { grant_type: 'password', client_id: 'admin-cli', username: 'admin', password: 'admin' },
    })
    expect(token.status(), 'the Keycloak administrator signs in').toBe(200)
    const headers = { Authorization: `Bearer ${(await token.json()).access_token}` }
    const admin = `${keycloak}/admin/realms/${realm}`

    const users = await (await request.get(`${admin}/users?username=${username}&exact=true`, { headers })).json()
    expect(users, `Keycloak user ${username}`).toHaveLength(1)
    const groups = await (await request.get(`${admin}/groups?search=${group}&exact=true`, { headers })).json()
    expect(groups, `Keycloak group ${group}`).toHaveLength(1)

    const removed = await request.delete(`${admin}/users/${users[0].id}/groups/${groups[0].id}`, { headers })
    expect(removed.status()).toBe(204)
}

test('a provider signs users in, owns their mapped groups and refuses the others', async ({ browser, request }) => {
    const adminContext = await browser.newContext()
    const aliceContext = await browser.newContext()
    const bobContext = await browser.newContext()
    const adminPage = await adminContext.newPage()
    const alicePage = await aliceContext.newPage()
    const bobPage = await bobContext.newPage()

    await login(adminPage)

    await test.step('the login page has a button for the provider, named as the config says', async () => {
        await alicePage.goto(`${url}/login`)
        await expect(alicePage.getByTestId('oidc-submit-keycloak')).toHaveText('Sign in with Keycloak')
        const icon = alicePage.getByTestId('oidc-submit-keycloak').locator('img')
        await expect(icon, 'a slug that is a known provider gets its mark').toHaveAttribute(
            'src',
            '/auth/assets/providers/keycloak.svg',
        )
        expect(
            await icon.evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0),
            'and the server serves it',
        ).toBe(true)
        await expect(alicePage.getByTestId('login-form'), 'the local form stays').toBeVisible()
    })

    await test.step('a user of the allowed group signs in and gets the mapped group', async () => {
        await signInThroughKeycloak(alicePage, 'kc-alice', 'kc-alice-password')
        await expect(alicePage).toHaveURL(new RegExp(`^${url}/`))
        await expect(alicePage).not.toHaveURL(/\/login/)

        const me = await whoami(alicePage)
        expect(me.username, 'the name comes from preferred_username').toBe('kc-alice')
        expect(me.groups, 'telescope-admins of the provider is the group admins here').toContain('admins')
    })

    await test.step('an admin sees the account with its provider', async () => {
        const response = await adminPage.request.get(`${url}/ui/v1/rbac/users/kc-alice`)
        const body = await response.json()
        expect(body.result).toBe(true)
        expect(body.data.provider).toBe('oidc:keycloak')
        expect(body.data.first_name).toBe('Alice')

        await adminPage.goto(`${url}/rbac/users/kc-alice`)
        await expect(adminPage.getByText('OIDC (keycloak)')).toBeVisible()
    })

    await test.step('a user outside the required group is refused and gets no account', async () => {
        const refusal = bobPage.waitForResponse((response) => response.url().includes('/login/oidc/keycloak/callback'))
        await signInThroughKeycloak(bobPage, 'kc-bob', 'kc-bob-password')
        expect((await refusal).status(), 'required_claims refuses at the callback').toBe(403)
        await expect(bobPage.getByText('This account is not allowed to sign in to Telescope.')).toBeVisible()
        const details = bobPage.getByTestId('login-error-details')
        await expect(details.locator('pre'), 'the details are closed until asked for').toBeHidden()
        await details.locator('summary').click()
        await expect(details.locator('pre')).toContainText('code: required_claims_not_met')
        await expect(details.locator('pre')).toContainText('provider: oidc:keycloak')
        await expect(details.locator('pre')).toContainText('request: ')
        await expect(bobPage.getByTestId('login-form'), 'the refusal is the login page, not bare JSON').toBeVisible()

        const session = await bobPage.request.get(`${url}/ui/v1/auth/whoami`)
        expect(session.status(), 'no session was made').toBe(401)
        const account = await (await adminPage.request.get(`${url}/ui/v1/rbac/users/kc-bob`)).json()
        expect(account.result, 'and no user').toBe(false)
    })

    await test.step('a group taken away at the provider is gone after the next sign-in', async () => {
        await leaveGroup(request, 'kc-alice', 'telescope-admins')

        await alicePage.goto(`${url}/logout`)
        const confirmLogout = alicePage.getByTestId('logout-submit')
        if (await confirmLogout.isVisible().catch(() => false)) {
            await confirmLogout.click()
        }
        await expect(alicePage).toHaveURL(/\/login/)

        // Keycloak still has its own session for her, so the button goes
        // through without the form -- and with a new token.
        await alicePage.getByTestId('oidc-submit-keycloak').click()
        await expect(alicePage).toHaveURL(new RegExp(`^${url}/`))
        await expect(alicePage).not.toHaveURL(/\/login/)

        const me = await whoami(alicePage)
        expect(me.username).toBe('kc-alice')
        expect(me.groups, 'the provider owns the membership in a mapped group').not.toContain('admins')
    })

    await adminContext.close()
    await aliceContext.close()
    await bobContext.close()
})
