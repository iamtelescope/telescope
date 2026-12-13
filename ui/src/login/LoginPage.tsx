import { Alert, Button, TextInput, Text } from '@gravity-ui/uikit'

import { AuthLayout } from './AuthLayout'
import { T } from './tokens'

/**
 * The one piece of runtime script, carried over verbatim from the old template:
 * when a single provider is forced, the page submits straight to it instead of
 * making the reader click a button they have no alternative to.
 */
const forceClick = (id: string) =>
    `document.addEventListener("DOMContentLoaded",function(){document.getElementById("${id}").click()});`

/**
 * The server-rendered login page, built from the same Gravity components as the
 * app so the two look like one product.
 *
 * Prerendered to static HTML at build time (`make login-template`) and committed
 * as `server/internal/auth/templates/login.html`. It never runs in a browser:
 * no client bundle, no hydration, no React at runtime.
 *
 * Go template actions cannot be written inline as `{{ .CSRFToken }}` because
 * React escapes quotes in text nodes, which would corrupt actions like
 * `{{ if eq .ForceAuthProvider "github" }}`. They are emitted as plain-ASCII
 * tokens and substituted after rendering — see ./tokens.
 */
export function LoginPage() {
    return (
        <AuthLayout heading="Sign in to your account">
            {/* Before the form, so a failed attempt is the first thing read
                rather than something found under the fields. */}
            {T.ifError}
            <Alert theme="danger" message={T.error} />
            {/* What a failed sign-in through a provider adds: lines for the
                administrator, closed until asked for. A plain <details>, not
                Gravity's Disclosure: this page has no script to open it. */}
            {T.ifErrorDetails}
            <details className="login-error-details" data-qa="login-error-details">
                <summary>Show details</summary>
                <pre>{T.errorDetails}</pre>
            </details>
            {T.end}
            {T.end}

            <form action={`${T.base}/login`} method="post" data-qa="login-form" className="login-form">
                <input type="hidden" name="_csrf" value={T.csrf} />
                <input type="hidden" name="next" value={T.next} />

                <div className="login-field">
                    <Text variant="subheader-1">Username</Text>
                    <TextInput
                        name="username"
                        size="l"
                        autoComplete="username"
                        defaultValue={T.username}
                        controlProps={{ required: true }}
                    />
                </div>

                <div className="login-field">
                    <Text variant="subheader-1">Password</Text>
                    <TextInput
                        name="password"
                        type="password"
                        size="l"
                        autoComplete="current-password"
                        controlProps={{ required: true }}
                    />
                </div>

                <Button view="action" size="l" type="submit" width="max" qa="login-submit">
                    Sign in
                </Button>
            </form>

            {T.ifGithub}
            <form action={`${T.base}/login/github`} method="GET" data-qa="github-form" className="login-sso">
                <Button id="github_submit" view="outlined" size="l" type="submit" width="max" qa="github-submit">
                    <Button.Icon>
                        <img src={T.githubIcon} alt="" className="login-sso-icon" />
                    </Button.Icon>
                    Sign in with GitHub
                </Button>
            </form>
            {T.ifForceGithub}
            <script dangerouslySetInnerHTML={{ __html: forceClick('github_submit') }} />
            {T.end}
            {T.end}

            {/* One button for each entry of auth.providers.oidc. The slug is
                lowercase letters, digits and hyphens, so it is safe in a URL,
                an id and the script below. */}
            {T.eachOidc}
            <form
                action={`${T.rootBase}/login/oidc/${T.oidcSlug}`}
                method="GET"
                data-qa={`oidc-form-${T.oidcSlug}`}
                className="login-sso"
            >
                <Button
                    id={`oidc_submit_${T.oidcSlug}`}
                    view="outlined"
                    size="l"
                    type="submit"
                    width="max"
                    qa={`oidc-submit-${T.oidcSlug}`}
                >
                    <Button.Icon>
                        <img src={T.oidcIcon} alt="" className="login-sso-icon" />
                    </Button.Icon>
                    {T.oidcButton}
                </Button>
            </form>
            {T.ifForceOidc}
            <script dangerouslySetInnerHTML={{ __html: forceClick(`oidc_submit_${T.oidcSlug}`) }} />
            {T.end}
            {T.end}
        </AuthLayout>
    )
}
