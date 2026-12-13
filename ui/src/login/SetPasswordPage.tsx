import { Alert, Button, TextInput, Text } from '@gravity-ui/uikit'

import { AuthLayout } from './AuthLayout'
import { T } from './tokens'

/**
 * Keep in step with `minPasswordLen` in server/internal/auth/handlers.go. The
 * server is the one that enforces it; this only saves a round-trip.
 */
const MIN_PASSWORD_LENGTH = 8

/**
 * Shown in place of the ordinary post-login redirect when the value entered
 * in the login form's password field turned out to be a still-valid invite
 * code (`telescope user create --invite`) rather than a password -- see
 * postLogin in server/internal/auth/handlers.go.
 *
 * There is no GET route for this page and no link anywhere points at it: the
 * code only ever travels as a POST body, first into /login, then straight
 * back out again in this page's own hidden field into /set-password. Putting
 * it in a URL at any point would leak it into access logs, browser history
 * and the Referer header for no reason -- the admin who generated it hands it
 * to the new user out of band, not by emailing a clickable link.
 */
export function SetPasswordPage() {
    return (
        <AuthLayout heading="Choose a password">
            {T.ifError}
            <Alert theme="danger" message={T.error} />
            {T.end}

            {T.ifCode}
            <form action={`${T.base}/set-password`} method="post" data-qa="set-password-form" className="login-form">
                <input type="hidden" name="_csrf" value={T.csrf} />
                <input type="hidden" name="next" value={T.next} />
                <input type="hidden" name="username" value={T.username} />
                <input type="hidden" name="code" value={T.code} />

                <div className="login-field">
                    <Text variant="subheader-1">New password</Text>
                    <TextInput
                        name="new_password"
                        type="password"
                        size="l"
                        autoComplete="new-password"
                        controlProps={{ required: true, minLength: MIN_PASSWORD_LENGTH, autoFocus: true }}
                    />
                </div>

                <div className="login-field">
                    <Text variant="subheader-1">Confirm password</Text>
                    <TextInput
                        name="confirm_password"
                        type="password"
                        size="l"
                        autoComplete="new-password"
                        controlProps={{ required: true, minLength: MIN_PASSWORD_LENGTH }}
                    />
                </div>

                <Button view="action" size="l" type="submit" width="max" qa="set-password-submit">
                    Set password
                </Button>
            </form>
            {T.elseNoCode}
            <div className="login-form" data-qa="set-password-dead-end">
                <Text variant="body-1">
                    Ask an administrator to issue you a new invite code, then sign in with it below.
                </Text>
                <Button view="action" size="l" width="max" href={`${T.base}/login`} qa="set-password-back-to-login">
                    Back to sign in
                </Button>
            </div>
            {T.end}
        </AuthLayout>
    )
}
